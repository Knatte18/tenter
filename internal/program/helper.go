// helper.go holds the daemon's side of a process that helps it:
// how it is started, what passes between the two as one JSON object on each line, and how it is ended.

package program

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"os/exec"
	"slices"
	"sync"
	"syscall"
	"time"

	"github.com/Knatte18/tenter/internal/form"
	"github.com/Knatte18/tenter/internal/place"
)

// The most that is kept of what a helper says.
const (
	// maxHelperLine is the most that one message holds.
	maxHelperLine = 1 << 20
	// maxHelperErrors is the most that is kept of what a helper writes to its errors.
	maxHelperErrors = 64 << 10
)

// Waits holds how long a helper is waited for.
type Waits struct {
	// Answer is the longest wait for a helper to be ready, for it to take a message and for each answer about a tent.
	Answer time.Duration
	// End is the longest wait for its end.
	End time.Duration
}

// helperKind is what sets one helper apart from the others.
type helperKind struct {
	// name is what the user knows the helper by.
	name string
	// command holds the full path of the program, and its arguments.
	command []string
	// environment holds the variables that the helper is told, each as NAME=value.
	environment []string
	// askToServe returns the message that asks the helper to serve a tent.
	askToServe func(tent helperTent) (any, error)
	// waitForLogin waits until the login of an entry of the tent is renewed, given the place of the entry in its list.
	// It gives an error for an entry that the helper may not ask about.
	// It is nil for a helper that may not ask at all.
	waitForLogin func(tent string, entry int) (WaitResult, error)
}

// helper is a process that helps the daemon. It is safe for use by several goroutines at once.
//
// A helper that has failed stays failed, and every later call that waits for it returns the same reason.
// The reason holds bytes of the helper as they are.
type helper struct {
	kind    helperKind
	command *exec.Cmd
	socket  net.Conn
	waits   Waits
	report  func(text string)
	guard   func(work func())
	// said is written until gone is closed, and read only after that.
	said errorText

	// ready gets the refusal of the answer to the first message, which is nil when the helper is ready.
	ready chan *form.Bytes
	// failed gets the reason once, when the helper fails.
	failed chan error
	// down is closed when the helper has failed, after failure is set.
	down    chan struct{}
	failure error
	failing sync.Once
	// gone is closed when the process has been waited for.
	gone chan struct{}
	// deaf is closed when nothing more of what the helper says is read.
	deaf chan struct{}

	// sending is held while a message is written.
	sending sync.Mutex

	mutex sync.Mutex
	// asked holds who waits for the answer about each tent, by the tent's name, in the order of asking.
	asked map[string][]chan *form.Bytes
}

// helperTent is a tent that a helper is asked to serve.
type helperTent struct {
	name         string
	socketFolder string
	// bwrap and git are the full paths of those programs outside. git is empty when the machine has none.
	bwrap, git string
	list       place.List
}

// askGuard returns the message that asks the git guard to serve the tent.
func askGuard(tent helperTent) (any, error) {
	list, err := tent.list.Encode()
	return guardServeMessage{
		Message:      ServeKind,
		Tent:         form.Bytes(tent.name),
		SocketFolder: form.Bytes(tent.socketFolder),
		Bwrap:        form.Bytes(tent.bwrap),
		Git:          form.OrNull(form.Bytes(tent.git)),
		List:         list,
	}, err
}

// askProxy returns the message that asks the proxy to serve the tent.
func askProxy(tent helperTent) (any, error) {
	network, err := tent.list.EncodeNetwork()
	return ProxyServeMessage{
		Message:      ServeKind,
		Tent:         form.Bytes(tent.name),
		SocketFolder: form.Bytes(tent.socketFolder),
		Network:      network,
	}, err
}

// helperMessage is a message of a helper. The answer to the first message has an empty Message.
type helperMessage struct {
	Message string      `json:"message"`
	Version int         `json:"version"`
	Tent    form.Bytes  `json:"tent"`
	Refusal *form.Bytes `json:"refusal"`
	Text    form.Bytes  `json:"text"`
	Number  int         `json:"number"`
	Entry   int         `json:"entry"`
}

// errorText keeps the start of what is written to it, up to maxHelperErrors.
type errorText struct {
	kept bytes.Buffer
}

// Write implements io.Writer.
func (text *errorText) Write(written []byte) (int, error) {
	text.kept.Write(written[:min(len(written), maxHelperErrors-text.kept.Len())])
	return len(written), nil
}

// startHelper starts a helper of the kind given, and sends it the first message.
// The helper gets its socket to the daemon as number 3 and lock as number 4.
// report gets each text that the helper has for the user, not escaped, and guard runs the work of each goroutine.
// The kernel kills the helper when the calling thread ends,
// so the caller must be locked to a thread that lives as long as the helper should.
func startHelper(kind helperKind, lock *os.File, waits Waits, report func(text string),
	guard func(work func())) (*helper, error) {
	pair, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	ours, theirs := os.NewFile(uintptr(pair[0]), "helper"), os.NewFile(uintptr(pair[1]), "daemon")
	defer theirs.Close()
	socket, err := net.FileConn(ours)
	ours.Close()
	if err != nil {
		return nil, err
	}
	command := exec.Command(kind.command[0], kind.command[1:]...)
	one := &helper{
		kind:    kind,
		command: command,
		socket:  socket,
		waits:   waits,
		report:  report,
		guard:   guard,
		ready:   make(chan *form.Bytes, 1),
		failed:  make(chan error, 1),
		down:    make(chan struct{}),
		gone:    make(chan struct{}),
		deaf:    make(chan struct{}),
		asked:   map[string][]chan *form.Bytes{},
	}
	command.Dir = "/"
	command.Env = []string{}
	command.ExtraFiles = []*os.File{theirs, lock}
	command.Stderr = &one.said
	// A process that the helper leaves behind can hold its errors open.
	command.WaitDelay = waits.End
	command.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	if err := command.Start(); err != nil {
		socket.Close()
		return nil, err
	}
	go guard(func() {
		// How the process ended is in its state.
		_ = command.Wait()
		close(one.gone)
	})
	go guard(one.read)
	one.send(FirstMessage{Version: HelperVersion, Environment: form.Texts(kind.environment)})
	return one, nil
}

// waitUntilReady waits for the answer to the first message.
// It returns an error when the helper is not ready, has failed or gives no answer in time, or when ctx is done.
func (one *helper) waitUntilReady(ctx context.Context) error {
	return one.await(ctx, one.ready)
}

// serve asks the helper to serve the tent, and returns when it does.
// It returns an error when the helper refuses the tent, has failed or gives no answer in time, or when ctx is done.
func (one *helper) serve(ctx context.Context, tent helperTent) error {
	message, err := one.kind.askToServe(tent)
	if err != nil {
		return err
	}
	answer := make(chan *form.Bytes, 1)
	one.mutex.Lock()
	one.asked[tent.name] = append(one.asked[tent.name], answer)
	one.mutex.Unlock()
	one.send(message)
	return one.await(ctx, answer)
}

// forget tells the helper that the tent called name has ended.
func (one *helper) forget(name string) {
	one.send(ForgetMessage{Message: ForgetKind, Tent: form.Bytes(name)})
}

// await waits for an answer of the helper, and returns its refusal or why none came.
func (one *helper) await(ctx context.Context, answer <-chan *form.Bytes) error {
	refused := func(refusal *form.Bytes) error {
		if refusal == nil {
			return nil
		}
		return errors.New(string(*refusal))
	}
	select {
	case refusal := <-answer:
		return refused(refusal)
	case <-one.down:
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(one.waits.Answer):
		one.fail(errors.New("it gave no answer in time"))
	}
	// An answer that came before the failure still counts.
	select {
	case refusal := <-answer:
		return refused(refusal)
	default:
		return one.failure
	}
}

// send writes the message on a line of its own, unless the helper has failed.
// When that cannot be done, the helper has failed once send returns.
func (one *helper) send(message any) {
	line, err := json.Marshal(message)
	if err != nil {
		panic(err)
	}
	one.sending.Lock()
	defer one.sending.Unlock()
	select {
	case <-one.down:
		return
	default:
	}
	err = one.socket.SetWriteDeadline(time.Now().Add(one.waits.Answer))
	if err == nil {
		_, err = one.socket.Write(append(line, '\n'))
	}
	switch {
	case errors.Is(err, os.ErrDeadlineExceeded):
		one.fail(errors.New("it reads no more"))
	case err != nil:
		// The other end is closed, and the reader finds out why.
		<-one.down
	}
}

// fail has the helper count as failed for the reason, unless it does already.
func (one *helper) fail(reason error) {
	one.failing.Do(func() {
		one.failure = reason
		close(one.down)
		one.failed <- reason
	})
}

// read takes what the helper says until it can be heard no longer, and has the helper count as failed then.
func (one *helper) read() {
	defer close(one.deaf)
	lines := bufio.NewScanner(one.socket)
	lines.Buffer(nil, maxHelperLine)
	for lines.Scan() {
		if err := one.take(lines.Bytes()); err != nil {
			one.fail(err)
			return
		}
	}
	if errors.Is(lines.Err(), bufio.ErrTooLong) {
		one.fail(errors.New("it said more than a message holds"))
		return
	}
	select {
	case <-one.gone:
		one.fail(fmt.Errorf("it ended with %v: %s", one.command.ProcessState, one.said.kept.Bytes()))
	case <-time.After(one.waits.End):
		one.fail(errors.New("it closed its socket"))
	}
}

// take acts on one line of the helper.
func (one *helper) take(line []byte) error {
	message, err := readHelperMessage(line)
	if err != nil {
		return err
	}
	switch message.Message {
	case "":
		select {
		case one.ready <- message.Refusal:
		default:
			return errors.New("it answered the first message twice")
		}
	case ServesKind:
		name := string(message.Tent)
		one.mutex.Lock()
		defer one.mutex.Unlock()
		waiting := one.asked[name]
		if len(waiting) == 0 {
			return errors.New("it answered about a tent that it was not asked about")
		}
		waiting[0] <- message.Refusal
		one.asked[name] = waiting[1:]
	case WaitKind:
		if one.kind.waitForLogin == nil {
			return errors.New("it asked about a login, and is not to know of any")
		}
		go one.guard(func() { one.answerWait(message) })
	case ReportKind:
		one.report(string(message.Text))
	}
	return nil
}

// answerWait tells the helper what comes of waiting for the login that its message asks about.
func (one *helper) answerWait(message helperMessage) {
	result, err := one.kind.waitForLogin(string(message.Tent), message.Entry)
	if err != nil {
		one.fail(err)
		return
	}
	one.send(WaitedMessage{Message: WaitedKind, Number: message.Number, Result: result})
}

// readHelperMessage returns the message that line holds.
// It refuses another version, a message of an unknown kind, and one with other fields than its kind has.
func readHelperMessage(line []byte) (helperMessage, error) {
	var message helperMessage
	var fields map[string]json.RawMessage
	if err := errors.Join(json.Unmarshal(line, &fields), json.Unmarshal(line, &message)); err != nil {
		return helperMessage{}, fmt.Errorf("it said what cannot be read: %w", err)
	}
	var wanted []string
	switch message.Message {
	case "":
		if message.Version != HelperVersion {
			return helperMessage{}, errors.New("it is of another version of tenter")
		}
		wanted = []string{"refusal", "version"}
	case ServesKind:
		wanted = []string{"message", "refusal", "tent"}
	case WaitKind:
		wanted = []string{"entry", "message", "number", "tent"}
	case ReportKind:
		wanted = []string{"message", "text"}
	default:
		return helperMessage{}, errors.New("it said a message of an unknown kind")
	}
	if !slices.Equal(slices.Sorted(maps.Keys(fields)), wanted) {
		return helperMessage{}, errors.New("it said a message with a field that is unknown or missing")
	}
	return message, nil
}

// endHelpers tells the helpers that nothing more comes, and waits for all of them together for as long as wait.
// It kills those that are left, and returns when each process is gone.
// What a helper reports until then is still taken.
func endHelpers(helpers []*helper, wait time.Duration) {
	for _, one := range helpers {
		// This fails for a socket that is closed already.
		_ = one.socket.(*net.UnixConn).CloseWrite()
	}
	waited, stop := context.WithTimeout(context.Background(), wait)
	defer stop()
	for _, one := range helpers {
		select {
		case <-one.gone:
		case <-waited.Done():
			// This fails for a process that has been waited for.
			_ = one.command.Process.Kill()
			<-one.gone
		}
		// A process that the helper leaves behind can hold its socket open.
		select {
		case <-one.deaf:
		case <-waited.Done():
		}
		one.socket.Close()
	}
}
