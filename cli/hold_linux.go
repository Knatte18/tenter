//go:build linux

// hold_linux.go is the git check watcher's hold service, the server side of `tenter freeze`.
// The watcher listens on a socket beside its start's registration file.
// A verb asks it there to hold the start frozen.
// The first hold freezes the start's cgroup, looks for git lock files and runs the full check.
// A hold lasts as long as its connection.
// The last release takes the trees into the record again, hands tenter the record and thaws the start.

package cli

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/tenter/internal/cgroup"
	"github.com/Knatte18/tenter/tenter"
)

// The kinds of request a verb writes to the watcher's socket.
const (
	// pathsKind asks for the redirect paths the watcher's record holds.
	pathsKind = "paths"
	// holdKind asks to hold the start frozen until the connection closes.
	holdKind = "hold"
)

// requestWait is how long the watcher waits for a connection's request, and a verb for the answer to a paths request.
const requestWait = 2 * time.Second

// startCgroupPrefix opens the name of a git_check start's cgroup.
const startCgroupPrefix = "tenter-"

// The answers the watcher gives to the parent's last stop.
const (
	// stopAnswerEnding says that the watcher ends and takes no more holds.
	stopAnswerEnding = "ending"
	// stopAnswerHeld says that a hold is live or the hold service works on the record.
	stopAnswerHeld = "held"
)

// commandLastStop asks the watcher whether it may end, once the fixed wait without a hold has passed.
const commandLastStop = "last-stop"

// holdRequest is the one message a verb writes to the watcher's socket, as one JSON line.
type holdRequest struct {
	// Kind is pathsKind or holdKind.
	Kind string
	// Cgroup is the directory of the command's cgroup, which the watcher kills at the release.
	Cgroup string `json:",omitempty"`
	// GitDirs are the git directory and the common directory the verb resolved, in which the watcher looks for lock files.
	GitDirs []string `json:",omitempty"`
}

// holdAnswer is a message of the watcher to a verb, as one JSON line.
// It answers a paths request, a hold request, and, after the connection's write side closes, the release.
type holdAnswer struct {
	// Ending says that the watcher ends and refuses the hold.
	Ending bool `json:",omitempty"`
	// Refusal is the line of a refused hold or request.
	Refusal string `json:",omitempty"`
	// Lines are the lines of the freeze check's findings, or of the re-record at a release, for the verb to print.
	Lines []string `json:",omitempty"`
	// RedirectPaths answer a paths request.
	RedirectPaths []string `json:",omitempty"`
}

// heldPeer is the process on the other end of a connection.
type heldPeer struct {
	// pid is the peer's pid in the watcher's PID namespace.
	pid int
	// cgroup is the directory of the peer's cgroup.
	cgroup string
}

// freezeResult is what the freeze check made of one freeze: the lines its findings print, and a refusal of the hold.
type freezeResult struct {
	lines   []string
	refusal string
}

// freezeEpisode is the freeze the live holds share, from the first hold until the last release.
type freezeEpisode struct {
	// done closes once the freeze check's goroutine has set result.
	done   chan struct{}
	result freezeResult
	// lockDirs are the directories the holds named for the look for lock files; the hold lock guards them.
	lockDirs []string
	// searched are the directories the look searched, set before done closes.
	searched []string
}

// holdState is the hold service's state, shared with the watcher's event loop.
// Its mutex is the hold lock.
// It is held only while the state changes and across a thaw, never across a freeze's wait, the check or a re-record.
type holdState struct {
	mutex sync.Mutex
	// cond is signalled whenever the state may have become idle.
	cond *sync.Cond
	// live counts the holds accepted and not yet released.
	live int
	// checking is set from the first hold's acceptance until the freeze check's goroutine has ended.
	checking bool
	// thawedBatch is set while the watch holds a batch that it has not yet judged or dropped.
	// The batch is one read during a check that no live hold waits for.
	thawedBatch bool
	// releasing is set from the last hold's release until the start is thawed.
	releasing bool
	// ending is set once the watcher takes no more holds.
	ending bool
	// drainsAsked counts the drains of the inotify descriptor the hold service has asked for.
	drainsAsked uint64
	// episode is the freeze the live holds share, or nil while none is live.
	episode *freezeEpisode
	// redirects are the redirect paths the record held when the service last looked, for a paths request made while busy.
	redirects []string
}

// newHoldState answers a hold state with no hold.
func newHoldState() *holdState {
	state := new(holdState)
	state.cond = sync.NewCond(&state.mutex)
	return state
}

// busy reports whether the hold service uses the record, or a hold is live.
// The caller holds the hold lock.
func (state *holdState) busy() bool {
	return state.checking || state.live > 0 || state.releasing
}

// answerLastStop answers the parent's last stop, and marks the watcher ending when nothing is live or busy.
func (state *holdState) answerLastStop() string {
	state.mutex.Lock()
	defer state.mutex.Unlock()
	if !state.ending && state.busy() {
		return stopAnswerHeld
	}
	state.ending = true
	state.cond.Broadcast()
	return stopAnswerEnding
}

// waitUntilEnding returns once the watcher is marked ending.
// The watcher marks itself ending as soon as no hold is live, the state is not busy and the last release is reported.
func (state *holdState) waitUntilEnding() {
	state.mutex.Lock()
	defer state.mutex.Unlock()
	for !state.ending {
		if !state.busy() {
			state.ending = true
			break
		}
		state.cond.Wait()
	}
}

// holdServer serves the hold socket of one start.
type holdServer struct {
	state *holdState
	// record is the watcher's record, which the hold service uses only while the state is busy.
	record *tenter.GitRecord
	// cgroup is the directory of the start's cgroup.
	cgroup string
	// registrationFile is the start's registration file, which names its trees for the lines.
	registrationFile string
	addWatch         tenter.GitAddWatch
	rename           tenter.GitRename
	messages         *outbox
	// end ends the start by killing its cgroup.
	end func()
	// drains carries the requests that have the inotify reader drop every event still queued.
	drains chan<- chan struct{}
	// stop closes once the program has ended.
	stop <-chan struct{}
}

// listenForHolds listens on the hold socket of the start whose cgroup is cgroupDir, with mode 0600.
// The socket sits in the registration directory and takes the cgroup's base name.
func listenForHolds(cgroupDir string) (*net.UnixListener, error) {
	registrations, err := registrationDirectory()
	if err != nil {
		return nil, err
	}
	socket := filepath.Join(registrations, filepath.Base(cgroupDir)+".sock")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		return nil, fmt.Errorf("tenter: listen on the hold socket %s: %w; %s", socket, err, registrationWayForward)
	}
	if err := os.Chmod(socket, 0o600); err != nil {
		listener.Close()
		return nil, fmt.Errorf("tenter: set the mode of the hold socket %s: %w; %s", socket, err, registrationWayForward)
	}
	return listener, nil
}

// serve takes each connection on listener and serves it from a goroutine, until the listener closes.
func (server *holdServer) serve(listener *net.UnixListener) {
	for {
		connection, err := listener.AcceptUnix()
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			time.Sleep(10 * time.Millisecond)
			continue
		}
		go server.handle(connection)
	}
}

// handle reads the request on connection, refuses it for its peer, and answers it.
func (server *holdServer) handle(connection *net.UnixConn) {
	defer connection.Close()
	reader := bufio.NewReader(connection)
	_ = connection.SetReadDeadline(time.Now().Add(requestWait))
	line, err := reader.ReadBytes('\n')
	if err != nil {
		return
	}
	_ = connection.SetReadDeadline(time.Time{})
	var request holdRequest
	if json.Unmarshal(line, &request) != nil {
		return
	}
	if refusal := server.refusalOf(connection, request); refusal != "" {
		_ = writeJSONLine(connection, holdAnswer{Refusal: refusal})
		return
	}
	switch request.Kind {
	case pathsKind:
		_ = writeJSONLine(connection, holdAnswer{RedirectPaths: server.redirectPaths()})
	case holdKind:
		server.hold(connection, reader, request)
	default:
		_ = writeJSONLine(connection, holdAnswer{Refusal: fmt.Sprintf("tenter: the git check's watcher takes no request %q", request.Kind)})
	}
}

// refusalOf answers the line that refuses request from the peer of connection, or "" for a request it takes.
// It refuses a peer it cannot read, one that has exited, one outside its user namespace and one in a start's cgroup.
// It refuses a hold naming a command cgroup that is not below the peer's own.
func (server *holdServer) refusalOf(connection *net.UnixConn, request holdRequest) string {
	peer, err := peerOf(connection)
	if err != nil {
		return fmt.Sprintf("tenter: the git check's watcher refuses a request from a peer it cannot take: %s", err)
	}
	if slices.ContainsFunc(strings.Split(peer.cgroup, "/"), func(name string) bool {
		return strings.HasPrefix(name, startCgroupPrefix)
	}) {
		return fmt.Sprintf("tenter: the git check's watcher refuses a request from a process in the cgroup %s, "+
			"which lies in the cgroup of a start", peer.cgroup)
	}
	command := filepath.Clean(request.Cgroup)
	if request.Kind == holdKind && (request.Cgroup == "" || command == peer.cgroup || !liesAtOrBeneathPath(command, peer.cgroup)) {
		return fmt.Sprintf("tenter: the git check's watcher refuses a hold naming the command cgroup %q, "+
			"which is not below the cgroup %s of the peer", request.Cgroup, peer.cgroup)
	}
	return ""
}

// peerOf answers the process on the other end of connection, taken through SO_PEERPIDFD.
// It reads the pid from the pidfd's fdinfo, and the process's user namespace and cgroup.
// It then checks that the pidfd shows the process still alive, so a reused pid cannot pass.
// It fails for a peer in another user namespace, one it cannot read and one that has exited.
func peerOf(connection *net.UnixConn) (heldPeer, error) {
	raw, err := connection.SyscallConn()
	if err != nil {
		return heldPeer{}, err
	}
	pidfd, optionErr := -1, error(nil)
	if err := raw.Control(func(descriptor uintptr) {
		pidfd, optionErr = unix.GetsockoptInt(int(descriptor), unix.SOL_SOCKET, unix.SO_PEERPIDFD)
	}); err != nil {
		return heldPeer{}, err
	}
	if optionErr != nil {
		return heldPeer{}, fmt.Errorf("take the pidfd of the peer: %w", optionErr)
	}
	defer unix.Close(pidfd)
	info, err := os.ReadFile("/proc/self/fdinfo/" + strconv.Itoa(pidfd))
	if err != nil {
		return heldPeer{}, err
	}
	pid := 0
	for _, line := range strings.Split(string(info), "\n") {
		if value, found := strings.CutPrefix(line, "Pid:"); found {
			pid, _ = strconv.Atoi(strings.TrimSpace(value))
		}
	}
	if pid <= 0 {
		return heldPeer{}, errors.New("the peer's pid is not in the watcher's PID namespace")
	}
	own, err := os.Readlink("/proc/self/ns/user")
	if err != nil {
		return heldPeer{}, err
	}
	theirs, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/ns/user")
	if err != nil {
		return heldPeer{}, err
	}
	if own != theirs {
		return heldPeer{}, errors.New("the peer is not in the watcher's user namespace")
	}
	dir, err := cgroup.ProcessDirectory(pid)
	if err != nil {
		return heldPeer{}, err
	}
	if err := unix.PidfdSendSignal(pidfd, 0, nil, 0); err != nil {
		return heldPeer{}, fmt.Errorf("the peer has exited: %w", err)
	}
	return heldPeer{pid: pid, cgroup: dir}, nil
}

// redirectPaths answers the redirect paths of the record: as they stand while the state is idle, else as they last stood.
func (server *holdServer) redirectPaths() []string {
	state := server.state
	state.mutex.Lock()
	defer state.mutex.Unlock()
	if !state.busy() {
		state.redirects = server.record.RedirectPaths()
	}
	return state.redirects
}

// trees answers the paths of the start's trees, from its registration file, else the names of its entries.
func (server *holdServer) trees() []string {
	var entry registration
	if body, err := os.ReadFile(server.registrationFile); err == nil && json.Unmarshal(body, &entry) == nil && len(entry.Trees) > 0 {
		return entry.Trees
	}
	return server.record.Entries()
}

// hold takes one hold on the start, with request, and keeps it until reader reaches the end of its connection.
// The first hold starts the freeze and its check; a later one waits for them under its own timeout and shares the answer.
// A hold that arrives while the state is busy with an earlier freeze or release waits for it.
// It also waits while the watch holds a batch read during a timed-out freeze's check.
// It is then taken as a first hold.
// A later hold looks for lock files in those of its git directories the freeze's look did not search.
// Its look runs under its own timeout too.
func (server *holdServer) hold(connection *net.UnixConn, reader *bufio.Reader, request holdRequest) {
	requested := time.Now()
	state := server.state
	state.mutex.Lock()
	for !state.ending && (state.releasing || (state.live == 0 && (state.checking || state.thawedBatch))) {
		state.cond.Wait()
	}
	if state.ending {
		state.mutex.Unlock()
		_ = writeJSONLine(connection, holdAnswer{Ending: true})
		return
	}
	state.live++
	first := state.episode == nil
	if first {
		state.episode = &freezeEpisode{done: make(chan struct{})}
		state.checking = true
	}
	episode := state.episode
	episode.lockDirs = append(episode.lockDirs, request.GitDirs...)
	state.mutex.Unlock()
	server.messages.send(watcherMessage{Held: true})
	deadline := requested.Add(holdTimeout)
	if first {
		// The first hold's timeout runs from the write to cgroup.freeze.
		deadline = time.Now().Add(holdTimeout)
		go server.freezeAndJudge(episode, deadline)
	}
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	const notInTime = "the hold was not taken in time"
	var result freezeResult
	select {
	case <-episode.done:
		result = episode.result
		if !first && result.refusal == "" {
			// The hold keeps the start frozen while it looks.
			// The look runs aside, so one stuck on a hung mount does not keep the start frozen past the timeout.
			unsearched := slices.DeleteFunc(slices.Clone(request.GitDirs), func(dir string) bool {
				return slices.Contains(episode.searched, dir)
			})
			looked := make(chan string, 1)
			go func() { looked <- server.lockFileRefusal(unsearched) }()
			select {
			case result.refusal = <-looked:
			case <-timer.C:
				result.refusal = server.freezeFailedLine(notInTime)
			}
		}
	case <-timer.C:
		result = freezeResult{refusal: server.freezeFailedLine(notInTime)}
	}
	if result.refusal != "" {
		server.refuse(connection, result)
		return
	}
	if writeJSONLine(connection, holdAnswer{Lines: result.lines}) == nil {
		_, _ = io.Copy(io.Discard, reader)
	}
	server.release(connection, request)
}

// freezeFailedLine answers the line of a hold refused because the start could not be frozen and checked in time.
func (server *holdServer) freezeFailedLine(cause string) string {
	return fmt.Sprintf("tenter: the freeze of the start with the trees %s in the cgroup %s failed: %s; "+
		"clear what keeps a task of the start from stopping, such as a hung mount, and run the command again, or end the start first",
		strings.Join(server.trees(), ", "), server.cgroup, cause)
}

// freezeAndJudge freezes the start's cgroup, looks for git lock files and runs the freeze check.
// It sets the episode's result.
// deadline is when the freeze must have shown the cgroup frozen.
func (server *holdServer) freezeAndJudge(episode *freezeEpisode, deadline time.Time) {
	episode.result = server.judgeFrozenStart(episode, deadline)
	close(episode.done)
	server.state.mutex.Lock()
	server.state.checking = false
	server.state.cond.Broadcast()
	server.state.mutex.Unlock()
}

// judgeFrozenStart is the freeze and the check of one episode, and answers what the holds are told.
// A finding kills the start's cgroup first, and is then renamed and reported to tenter and the verbs.
// A path the check could not settle refuses the holds.
func (server *holdServer) judgeFrozenStart(episode *freezeEpisode, deadline time.Time) freezeResult {
	if err := cgroup.Freeze(server.cgroup, deadline); err != nil {
		return freezeResult{refusal: server.freezeFailedLine(err.Error())}
	}
	state := server.state
	state.mutex.Lock()
	episode.searched = slices.Concat(server.record.GitDirectories(), episode.lockDirs)
	state.mutex.Unlock()
	if refusal := server.lockFileRefusal(episode.searched); refusal != "" {
		return freezeResult{refusal: refusal}
	}
	time.Sleep(holdCheckDelayForTests)
	judgment := tenter.JudgeGitPlaces(server.record)
	if !judgment.Found() {
		return freezeResult{}
	}
	server.end()
	findings := judgment.Rename(server.rename)
	server.messages.send(messageOfReport(gitWatchReport{findings: findings}))
	var result freezeResult
	for _, line := range gitCheckLines(findings) {
		result.lines = append(result.lines, line.Error())
	}
	for _, found := range findings {
		if found.Err != nil {
			result.refusal = fmt.Sprintf("tenter: the freeze check could not settle %s: %s; "+
				"make it readable or remove it, then run the command again", found.Path, found.Err)
			break
		}
	}
	return result
}

// lockFileRefusal answers the refusal of a hold for a git lock file at or below one of dirs, or "" where there is none.
// A look that fails refuses too.
func (server *holdServer) lockFileRefusal(dirs []string) string {
	lockFile, err := findLockFile(dirs)
	if err != nil {
		return fmt.Sprintf("tenter: look for a git lock file in the start's git directories: %s; "+
			"run the command again later, or end the start first", err)
	}
	if lockFile == "" {
		return ""
	}
	return fmt.Sprintf("tenter: the lock file %s lies in a git directory of the start with the trees %s, "+
		"and a process of the start may hold it; run the command again later, "+
		"or end the start and, once it has ended, remove the lock file if it is still there",
		lockFile, strings.Join(server.trees(), ", "))
}

// findLockFile answers the first path at or below one of dirs whose name ends `.lock`, `objects` directories excepted.
// It answers "" when there is none; a directory that does not exist holds none.
func findLockFile(dirs []string) (string, error) {
	for _, dir := range dirs {
		var found string
		err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					return nil
				}
				return err
			}
			if path == dir {
				return nil
			}
			if entry.IsDir() && path == filepath.Join(dir, "objects") {
				return fs.SkipDir
			}
			if strings.HasSuffix(entry.Name(), ".lock") {
				found = path
				return fs.SkipAll
			}
			return nil
		})
		if err != nil {
			return "", err
		}
		if found != "" {
			return found, nil
		}
	}
	return "", nil
}

// refuse ends a hold that the freeze did not give.
// It answers the refusal after it has thawed the start, when no other hold is live.
func (server *holdServer) refuse(connection *net.UnixConn, result freezeResult) {
	state := server.state
	// The hold lock stays taken from the thaw to the end of the busy state.
	// The events the thawed start raises are then judged only once the state is idle.
	state.mutex.Lock()
	state.live--
	last := state.live == 0
	if last {
		state.releasing = true
		state.episode = nil
		server.thaw()
	}
	server.messages.send(watcherMessage{Released: true})
	if last {
		state.releasing = false
		state.cond.Broadcast()
	}
	state.mutex.Unlock()
	_ = writeJSONLine(connection, holdAnswer{Refusal: result.refusal, Lines: result.lines})
}

// thaw thaws the start, and reports the failure of that to tenter, which ends the start.
func (server *holdServer) thaw() {
	if err := cgroup.Thaw(server.cgroup); err != nil {
		server.messages.send(watcherMessage{Line: fmt.Sprintf("tenter: thaw the start's cgroup %s: %s", server.cgroup, err)})
	}
}

// release ends a taken hold by killing the command's cgroup the hold's request named.
// At the last release it takes the trees into the record again, hands tenter the record and thaws the start.
// It answers the verb with the lines of the re-record.
func (server *holdServer) release(connection *net.UnixConn, request holdRequest) {
	server.settleCommandCgroup(request.Cgroup)
	state := server.state
	state.mutex.Lock()
	state.live--
	last := state.live == 0
	if last {
		state.releasing = true
		state.episode = nil
	}
	state.mutex.Unlock()
	var lines []string
	if last {
		lines = server.finishLastRelease()
	} else {
		server.messages.send(watcherMessage{Released: true})
	}
	_ = writeJSONLine(connection, holdAnswer{Lines: lines})
}

// settleCommandCgroup kills the command's cgroup at dir, waits for it to empty and removes it.
// A cgroup still populated makes the watcher kill the start, and tenter print a line saying so.
// A cgroup that is gone is passed over.
func (server *holdServer) settleCommandCgroup(dir string) {
	err := cgroup.Kill(dir)
	if err == nil {
		_ = cgroup.Remove(dir)
		return
	}
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	server.end()
	server.messages.send(watcherMessage{Line: fmt.Sprintf("tenter: the start was killed because the processes of the command "+
		"in the cgroup %s outlived the release: %s", dir, err)})
}

// finishLastRelease drops the events the command caused and takes the trees into the record again.
// It hands tenter the record, thaws the start last, and answers the lines of the re-record.
// A path the re-record refuses, and a failure that stops it, kill the start and rename nothing.
func (server *holdServer) finishLastRelease() []string {
	state := server.state
	state.mutex.Lock()
	state.drainsAsked++
	state.mutex.Unlock()
	server.drain()
	var lines, passed []string
	refused, err := server.record.Rerecord(server.addWatch)
	switch {
	case err != nil:
		lines = append(lines, fmt.Sprintf("tenter: take the trees of the start into the git check's record again "+
			"once the command has ended: %s; the start is ended, since the check cannot tell what the command changed", err))
		passed = server.trees()
		server.end()
	case len(refused) > 0:
		for _, found := range refused {
			lines = append(lines, found.Line)
			passed = append(passed, found.Path)
		}
		server.end()
	}
	encoded, err := server.record.MarshalBinary()
	if err != nil {
		lines = append(lines, fmt.Sprintf("tenter: encode the git check's record: %s", err))
		server.end()
	}
	for _, line := range lines {
		server.messages.send(watcherMessage{Line: line})
	}
	server.messages.send(watcherMessage{Released: true, Record: encoded, PassedOver: passed})
	// The hold lock stays taken from the thaw to the end of the busy state.
	// The events the thawed start raises are then judged only once the state is idle.
	state.mutex.Lock()
	server.thaw()
	state.redirects = server.record.RedirectPaths()
	state.releasing = false
	state.cond.Broadcast()
	state.mutex.Unlock()
	return lines
}

// drain has the inotify reader drop every event still queued, and returns once it has.
// It returns at once once the program has ended, since the reader then takes no request.
func (server *holdServer) drain() {
	request := make(chan struct{})
	select {
	case server.drains <- request:
		<-request
	case <-server.stop:
	}
}
