//go:build linux

// git_watcher_linux.go is the git check's watcher process and the parent's start of it.
// The parent starts tenter's own binary in the watcher role, in a process group of its own that dies with the parent.
// It hands the watcher the inotify descriptor the snapshot armed and one end of a socket pair, its channel to the parent.
// Over the channel the parent writes the snapshot and the start's forbidden elements, then the child's pidfd and a stop.
// The watcher writes a ready message, and then each report as one JSON line, through a queue that never blocks its loop.

package cli

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/tenter/tenter"
)

// The descriptors the watcher inherits from its parent, the first above standard error.
const (
	// watcherEventsDescriptor is the inotify descriptor the snapshot armed its watches on.
	watcherEventsDescriptor = 3
	// watcherChannelDescriptor is the watcher's end of the socket pair it talks to its parent over.
	watcherChannelDescriptor = 4
)

// gitWatcherStopWait is the most the parent waits for the watcher's last reports and its end once it has told it to stop.
const gitWatcherStopWait = 2 * time.Second

// The kinds of message the parent writes to the watcher.
const (
	// commandStart hands the watcher the snapshot, the forbidden elements to watch for and whether the start has namespaces.
	commandStart = "start"
	// commandPidfd announces the pidfd of the started child, which arrives with the message as SCM_RIGHTS.
	commandPidfd = "pidfd"
	// commandStop tells the watcher that the program has ended.
	commandStop = "stop"
)

// watcherCommand is one message from the parent to the watcher, written as one JSON line.
type watcherCommand struct {
	Kind       string
	Record     []byte                 `json:",omitempty"`
	Appearing  []tenter.ForbiddenPath `json:",omitempty"`
	Namespaces bool                   `json:",omitempty"`
	Entries    []string               `json:",omitempty"`
}

// watcherMessage is one message from the watcher to the parent, written as one JSON line.
// It is the ready message, a failure before ready, one line, or the findings of one judgment.
type watcherMessage struct {
	Ready    bool          `json:",omitempty"`
	Failure  string        `json:",omitempty"`
	Line     string        `json:",omitempty"`
	Findings []findingWire `json:",omitempty"`
}

// findingWire is the encoding of a tenter.GitFinding; Err is empty for a finding that renamed its path.
type findingWire struct {
	Entry string
	Path  string
	Aside string
	Err   string
}

// messageOfReport answers the message that carries report.
func messageOfReport(report gitWatchReport) watcherMessage {
	if report.line != nil {
		return watcherMessage{Line: report.line.Error()}
	}
	findings := make([]findingWire, 0, len(report.findings))
	for _, found := range report.findings {
		wire := findingWire{Entry: found.Entry, Path: found.Path, Aside: found.Aside}
		if found.Err != nil {
			wire.Err = found.Err.Error()
		}
		findings = append(findings, wire)
	}
	return watcherMessage{Findings: findings}
}

// reportOfMessage answers the report that message carries.
func reportOfMessage(message watcherMessage) gitWatchReport {
	if message.Line != "" {
		return gitWatchReport{line: errors.New(message.Line)}
	}
	findings := make([]tenter.GitFinding, 0, len(message.Findings))
	for _, wire := range message.Findings {
		found := tenter.GitFinding{Entry: wire.Entry, Path: wire.Path, Aside: wire.Aside}
		if wire.Err != "" {
			found.Err = errors.New(wire.Err)
		}
		findings = append(findings, found)
	}
	return gitWatchReport{findings: findings}
}

// writeJSONLine writes value to out as one JSON line.
func writeJSONLine(out io.Writer, value any) error {
	encoded, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = out.Write(append(encoded, '\n'))
	return err
}

// startGitWatcher starts the watcher process for record, the snapshot whose watches events, an inotify file, holds.
// The watcher inherits events and one end of a socket pair, and runs in a process group of its own.
// The kernel kills it when tenter's thread that started it exits, which that thread outlives until the watcher has ended.
// It hands the watcher record, appearing and namespaces, and answers once the watcher has armed its watches and is ready.
// A watcher that fails to arm, or closes its channel first, answers the failure it wrote or the closed channel.
func startGitWatcher(
	at mountPoint, record *tenter.GitRecord, appearing []tenter.ForbiddenPath, namespaces bool, events *os.File,
) (*gitWatcher, error) {
	encoded, err := record.MarshalBinary()
	if err != nil {
		return nil, fmt.Errorf("encode the snapshot: %w", err)
	}
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("make the socket pair to the watcher: %w", err)
	}
	channel := os.NewFile(uintptr(pair[0]), "git watcher channel")
	watcherEnd := os.NewFile(uintptr(pair[1]), "git watcher's end of the channel")
	// /proc/self/exe runs the image this process runs, even when its file has been replaced since the start.
	command := exec.Command("/proc/self/exe")
	command.Args = at.roleCommand(gitWatcherRole)
	command.Stderr = os.Stderr
	command.ExtraFiles = []*os.File{events, watcherEnd}
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	started := make(chan error, 1)
	go func() {
		// The kernel sends the death signal when the thread that started the watcher exits.
		// The goroutine keeps that thread, locked to it, until the watcher has ended.
		runtime.LockOSThread()
		err := command.Start()
		started <- err
		if err == nil {
			_ = command.Wait()
		}
	}()
	err = <-started
	watcherEnd.Close()
	if err != nil {
		channel.Close()
		return nil, err
	}
	process := command.Process
	refuse := func(cause error) (*gitWatcher, error) {
		_ = process.Kill()
		channel.Close()
		return nil, cause
	}
	entries := record.Entries()
	handoff := watcherCommand{
		Kind: commandStart, Record: encoded, Appearing: appearing, Namespaces: namespaces, Entries: entries,
	}
	if err := writeJSONLine(channel, handoff); err != nil {
		return refuse(fmt.Errorf("hand the watcher the snapshot: %w", err))
	}
	incoming := bufio.NewReader(channel)
	for ready := false; !ready; {
		message, err := readWatcherMessage(incoming)
		switch {
		case err != nil:
			return refuse(errors.New("the watcher closed its channel before it was ready"))
		case message.Failure != "":
			return refuse(errors.New(message.Failure))
		}
		ready = message.Ready
	}
	reports := make(chan gitWatchReport, 64)
	go func() {
		defer close(reports)
		for {
			message, err := readWatcherMessage(incoming)
			if err != nil {
				return
			}
			reports <- reportOfMessage(message)
		}
	}()
	// The descriptor stays open until tenter exits, so no number it held is reused for a message meant for the watcher.
	descriptor := int(channel.Fd())
	return &gitWatcher{
		reports: reports,
		sendPidfd: func(pidfd int) error {
			message := append(mustMarshal(watcherCommand{Kind: commandPidfd}), '\n')
			return unix.Sendmsg(descriptor, message, unix.UnixRights(pidfd), nil, 0)
		},
		stop:     func() { _ = writeJSONLine(channel, watcherCommand{Kind: commandStop}) },
		kill:     func() { _ = process.Kill() },
		stopWait: gitWatcherStopWait,
		entries:  entries,
	}, nil
}

// mustMarshal answers the JSON encoding of value, which holds only types the encoder takes.
func mustMarshal(value any) []byte {
	encoded, err := json.Marshal(value)
	if err != nil {
		panic(fmt.Sprintf("tenter: encode %T: %v", value, err))
	}
	return encoded
}

// readWatcherMessage reads one message of the watcher from incoming.
func readWatcherMessage(incoming *bufio.Reader) (watcherMessage, error) {
	line, err := incoming.ReadBytes('\n')
	if err != nil {
		return watcherMessage{}, err
	}
	var message watcherMessage
	return message, json.Unmarshal(line, &message)
}

// commandReader reads the parent's messages from the watcher's end of the channel, and keeps the descriptors they carry.
type commandReader struct {
	descriptor int
	// buffered holds what has been read and not yet cut into a message.
	buffered []byte
	// received holds the descriptors that arrived with messages, oldest first.
	received []int
}

// next answers the next message from the parent.
// It fails with io.EOF once the parent has closed its end.
func (reader *commandReader) next() (watcherCommand, error) {
	for cut := len(reader.buffered) > 0; ; {
		if line, rest, found := bytes.Cut(reader.buffered, []byte{'\n'}); cut && found {
			reader.buffered = rest
			var command watcherCommand
			return command, json.Unmarshal(line, &command)
		}
		data, control := make([]byte, 64<<10), make([]byte, unix.CmsgSpace(4))
		count, controlCount, _, _, err := unix.Recvmsg(reader.descriptor, data, control, unix.MSG_CMSG_CLOEXEC)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return watcherCommand{}, err
		}
		if count == 0 && controlCount == 0 {
			return watcherCommand{}, io.EOF
		}
		messages, err := unix.ParseSocketControlMessage(control[:controlCount])
		if err != nil {
			return watcherCommand{}, err
		}
		for _, message := range messages {
			descriptors, err := unix.ParseUnixRights(&message)
			if err != nil {
				return watcherCommand{}, err
			}
			reader.received = append(reader.received, descriptors...)
		}
		reader.buffered = append(reader.buffered, data[:count]...)
		cut = bytes.IndexByte(data[:count], '\n') >= 0
	}
}

// takeDescriptor answers the oldest descriptor that arrived and was not taken, or -1 for none.
func (reader *commandReader) takeDescriptor() int {
	if len(reader.received) == 0 {
		return -1
	}
	taken := reader.received[0]
	reader.received = reader.received[1:]
	return taken
}

// outbox queues the watcher's messages and writes them from a goroutine of its own, so a send never blocks.
type outbox struct {
	channel io.Writer
	mutex   sync.Mutex
	wake    *sync.Cond
	pending []watcherMessage
	closed  bool
	// written closes once the writer has written every queued message after close, or has failed a write.
	written chan struct{}
}

// newOutbox answers an outbox that writes to channel.
func newOutbox(channel io.Writer) *outbox {
	box := &outbox{channel: channel, written: make(chan struct{})}
	box.wake = sync.NewCond(&box.mutex)
	go box.write()
	return box
}

// send queues message.
func (box *outbox) send(message watcherMessage) {
	box.mutex.Lock()
	defer box.mutex.Unlock()
	box.pending = append(box.pending, message)
	box.wake.Signal()
}

// close stops the outbox taking messages and returns once the writer has written those queued.
func (box *outbox) close() {
	box.mutex.Lock()
	box.closed = true
	box.wake.Signal()
	box.mutex.Unlock()
	<-box.written
}

// write writes the queued messages until the outbox is closed and empty, or a write fails.
func (box *outbox) write() {
	defer close(box.written)
	for {
		box.mutex.Lock()
		for len(box.pending) == 0 && !box.closed {
			box.wake.Wait()
		}
		batch, closed := box.pending, box.closed
		box.pending = nil
		box.mutex.Unlock()
		for _, message := range batch {
			if writeJSONLine(box.channel, message) != nil {
				return
			}
		}
		if closed && len(batch) == 0 {
			return
		}
	}
}

// runGitWatcher runs the watcher role: it watches the trees of the snapshot its parent hands it.
// It arms its watches, writes the ready message, and runs the watch loop over the inotify events.
// An end of the start waits for the child's pidfd, which the parent sends, and runs on a goroutine of its own.
// A stop message from the parent has the loop read every event still queued before the watcher exits.
// A failure to decode what the parent handed it, or to arm a watch, goes to the parent over the channel.
func runGitWatcher(at mountPoint) int {
	channel := os.NewFile(watcherChannelDescriptor, "channel to the parent")
	incoming := &commandReader{descriptor: watcherChannelDescriptor}
	handoff, err := incoming.next()
	if err == nil && handoff.Kind != commandStart {
		err = fmt.Errorf("the first message is %q, not %q", handoff.Kind, commandStart)
	}
	if err != nil {
		return fail(at, exitRefused, fmt.Errorf("tenter: read what the git check's watcher watches: %w", err))
	}
	refuse := func(cause error) int {
		_ = writeJSONLine(channel, watcherMessage{Failure: cause.Error()})
		return exitRefused
	}
	record := new(tenter.GitRecord)
	if err := record.UnmarshalBinary(handoff.Record); err != nil {
		return refuse(fmt.Errorf("tenter: decode the git check's snapshot: %w", err))
	}
	stop := make(chan struct{})
	var stopOnce sync.Once
	stopLoop := func() { stopOnce.Do(func() { close(stop) }) }
	pidfds := make(chan int, 1)
	messages := newOutbox(channel)
	watch := gitWatch{
		record:    record,
		entries:   handoff.Entries,
		appearing: handoff.Appearing,
		addWatch:  gitAddWatch(watcherEventsDescriptor, unix.InotifyAddWatch),
		rename:    renameAsideBeneath,
		end:       func() { go endThroughPidfd(pidfds, stop, handoff.Namespaces) },
		report:    func(report gitWatchReport) { messages.send(messageOfReport(report)) },
	}
	if err := watch.arm(); err != nil {
		return refuse(err)
	}
	if err := writeJSONLine(channel, watcherMessage{Ready: true}); err != nil {
		return exitRefused
	}
	go func() {
		for {
			command, err := incoming.next()
			if err != nil {
				// The parent's end has closed, so no stop will come.
				stopLoop()
				return
			}
			switch command.Kind {
			case commandPidfd:
				if pidfd := incoming.takeDescriptor(); pidfd >= 0 {
					pidfds <- pidfd
				}
			case commandStop:
				stopLoop()
				return
			}
		}
	}()
	events := os.NewFile(watcherEventsDescriptor, "git check events")
	watch.run(readGitEvents(events, stop))
	messages.close()
	return 0
}

// endThroughPidfd ends the start through the pidfd that arrives on pidfds, on a duplicate of it.
// It drops the end when stop closes first, as for a child that never started.
func endThroughPidfd(pidfds <-chan int, stop <-chan struct{}, namespaces bool) {
	select {
	case pidfd := <-pidfds:
		duplicate, err := unix.FcntlInt(uintptr(pidfd), unix.F_DUPFD_CLOEXEC, 0)
		if err != nil {
			// Past the process's limit on open files the pidfd itself serves.
			endStart(pidfd, namespaces)
			return
		}
		unix.Close(pidfd)
		endStart(duplicate, namespaces)
	case <-stop:
	}
}
