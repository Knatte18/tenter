//go:build linux

// git_watcher_linux.go is the git check's watcher process and the parent's start of it.
// The parent starts tenter's own binary in the watcher role, in a process group of its own that dies with the parent.
// It hands the watcher the inotify descriptor the snapshot armed and one end of a socket pair, its channel to the parent.
// Over the channel the parent writes the snapshot, the start's forbidden elements and its cgroup, then a stop.
// The watcher ends the start by killing that cgroup, which tenter's own cgroup holds beside the watcher.
// The watcher writes a ready message, and then each report as one JSON line, through a queue that never blocks its loop.

package cli

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/tenter/internal/cgroup"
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
	// commandStart hands the watcher the snapshot, the forbidden elements to watch for and the start's cgroup.
	commandStart = "start"
	// commandStop tells the watcher that the program has ended.
	commandStop = "stop"
)

// watcherCommand is one message from the parent to the watcher, written as one JSON line.
type watcherCommand struct {
	Kind      string
	Record    []byte                 `json:",omitempty"`
	Appearing []tenter.ForbiddenPath `json:",omitempty"`
	// Cgroup is the directory of the start's cgroup, which the watcher kills to end the start.
	Cgroup  string   `json:",omitempty"`
	Entries []string `json:",omitempty"`
}

// watcherMessage is one message from the watcher to the parent, written as one JSON line.
// It is the ready message, a failure before ready, one line, the findings of one judgment, or a step of the hold service.
type watcherMessage struct {
	Ready    bool          `json:",omitempty"`
	Failure  string        `json:",omitempty"`
	Line     string        `json:",omitempty"`
	Findings []findingWire `json:",omitempty"`
	// Held reports a hold accepted, and Released a hold refused or released.
	Held     bool `json:",omitempty"`
	Released bool `json:",omitempty"`
	// Record is the encoded record the watcher hands tenter at the last release of a hold.
	Record []byte `json:",omitempty"`
	// PassedOver are the paths the watcher's re-record passed over.
	PassedOver []string `json:",omitempty"`
	// StopAnswer answers a last stop: stopAnswerEnding or stopAnswerHeld.
	StopAnswer string `json:",omitempty"`
}

// findingWire is the encoding of a tenter.GitFinding; Err is empty for a finding that renamed its path.
type findingWire struct {
	Entry    string
	Path     string
	Aside    string
	Err      string
	Gitlinks []string `json:",omitempty"`
	Places   []string `json:",omitempty"`
	Cause    string   `json:",omitempty"`
}

// messageOfReport answers the message that carries report.
func messageOfReport(report gitWatchReport) watcherMessage {
	message := watcherMessage{
		Held: report.held, Released: report.released, Record: report.record, PassedOver: report.passedOver,
		StopAnswer: report.stopAnswer,
	}
	if report.line != nil {
		message.Line = report.line.Error()
	}
	for _, found := range report.findings {
		wire := findingWire{
			Entry: found.Entry, Path: found.Path, Aside: found.Aside, Gitlinks: found.Gitlinks, Places: found.Places,
		}
		if found.Err != nil {
			wire.Err = found.Err.Error()
		}
		if found.Cause != nil {
			wire.Cause = found.Cause.Error()
		}
		message.Findings = append(message.Findings, wire)
	}
	return message
}

// reportOfMessage answers the report that message carries.
func reportOfMessage(message watcherMessage) gitWatchReport {
	report := gitWatchReport{
		held: message.Held, released: message.Released, record: message.Record, passedOver: message.PassedOver,
		stopAnswer: message.StopAnswer,
	}
	if message.Line != "" {
		report.line = errors.New(message.Line)
	}
	for _, wire := range message.Findings {
		found := tenter.GitFinding{
			Entry: wire.Entry, Path: wire.Path, Aside: wire.Aside, Gitlinks: wire.Gitlinks, Places: wire.Places,
		}
		if wire.Err != "" {
			found.Err = errors.New(wire.Err)
		}
		if wire.Cause != "" {
			found.Cause = errors.New(wire.Cause)
		}
		report.findings = append(report.findings, found)
	}
	return report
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
// It hands the watcher record, appearing and cgroupDir, the directory of the start's cgroup.
// It answers once the watcher has armed its watches and is ready.
// A watcher that fails to arm, or closes its channel first, answers the failure it wrote or the closed channel.
func startGitWatcher(
	at mountPoint, record *tenter.GitRecord, appearing []tenter.ForbiddenPath, cgroupDir string, events *os.File,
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
	handoff := watcherCommand{Kind: commandStart, Record: encoded, Appearing: appearing, Cgroup: cgroupDir, Entries: entries}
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
	return &gitWatcher{
		reports:  reports,
		stop:     func() { _ = writeJSONLine(channel, watcherCommand{Kind: commandStop}) },
		lastStop: func() { _ = writeJSONLine(channel, watcherCommand{Kind: commandLastStop}) },
		kill:     func() { _ = process.Kill() },
		stopWait: gitWatcherStopWait,
		entries:  entries,
		pid:      process.Pid,
	}, nil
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

// readWatcherCommand reads one message of the parent from incoming.
// It fails with io.EOF once the parent has closed its end.
func readWatcherCommand(incoming *bufio.Reader) (watcherCommand, error) {
	line, err := incoming.ReadBytes('\n')
	if err != nil {
		return watcherCommand{}, err
	}
	var command watcherCommand
	return command, json.Unmarshal(line, &command)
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
// It ends the start by killing the start's cgroup, and the loop renames a finding only once that kill has acted.
// A stop message from the parent has the loop read every event still queued before the watcher exits.
// A failure to decode what the parent handed it, or to arm a watch, goes to the parent over the channel.
func runGitWatcher(at mountPoint) int {
	channel := os.NewFile(watcherChannelDescriptor, "channel to the parent")
	incoming := bufio.NewReader(channel)
	handoff, err := readWatcherCommand(incoming)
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
	messages := newOutbox(channel)
	// A cgroup the kill leaves populated is tenter's to report, since it kills the cgroup again once the child exits.
	// A kill that fails before it acts is reported here, so that tenter ends the start another way.
	endStart := func() {
		if err := cgroup.Kill(handoff.Cgroup); cgroupKillFailed(handoff.Cgroup, err) {
			messages.send(messageOfReport(gitWatchReport{line: fmt.Errorf(
				"tenter: the git check's watcher could not kill the start's cgroup %s: %w", handoff.Cgroup, err)}))
		}
	}
	state := newHoldState()
	addWatch := gitAddWatch(watcherEventsDescriptor, unix.InotifyAddWatch)
	watch := gitWatch{
		record:    record,
		entries:   handoff.Entries,
		appearing: handoff.Appearing,
		addWatch:  addWatch,
		rename:    renameAsideBeneath,
		end:       endStart,
		report:    func(report gitWatchReport) { messages.send(messageOfReport(report)) },
		holds:     state,
	}
	if err := watch.arm(); err != nil {
		return refuse(err)
	}
	listener, err := listenForHolds(handoff.Cgroup)
	if err != nil {
		return refuse(err)
	}
	// Closing the listener removes the socket file.
	defer listener.Close()
	drains := make(chan chan struct{})
	state.redirects = record.RedirectPaths()
	server := &holdServer{
		state:            state,
		record:           record,
		cgroup:           handoff.Cgroup,
		registrationFile: filepath.Join(registrationDirectoryPath(), filepath.Base(handoff.Cgroup)+".json"),
		addWatch:         addWatch,
		rename:           renameAsideBeneath,
		messages:         messages,
		end:              endStart,
		drains:           drains,
		stop:             stop,
	}
	go server.serve(listener)
	if err := writeJSONLine(channel, watcherMessage{Ready: true}); err != nil {
		return exitRefused
	}
	// The reader goes on after a stop, since the last stop follows it; only a failed read of a command ends it.
	go func() {
		for {
			command, err := readWatcherCommand(incoming)
			// A closed end of the parent sends no stop.
			if err != nil {
				stopLoop()
				return
			}
			switch command.Kind {
			case commandStop:
				if firstStopDelayForTests > 0 {
					time.AfterFunc(firstStopDelayForTests, stopLoop)
				} else {
					stopLoop()
				}
			case commandLastStop:
				messages.send(watcherMessage{StopAnswer: state.answerLastStop()})
			}
		}
	}()
	events := os.NewFile(watcherEventsDescriptor, "git check events")
	watch.run(readGitEvents(events, stop, drains))
	// A reader that ended on a failed read leaves stop open, and a last release then waits for it in drain for ever.
	stopLoop()
	// The watcher takes holds until none is live, the hold service is idle and the last release is reported.
	state.waitUntilEnding()
	messages.close()
	return 0
}
