// daemon.go says things to the camp daemon, and lets requests wait for its answers about logins.

package proxy

import (
	"context"
	"encoding/json"
	"net"
	"sync"

	"github.com/Knatte18/tenter/internal/form"
	"github.com/Knatte18/tenter/internal/program"
)

// mostWaits is how many questions about the logins of one tent can be without an answer at once.
// A request that is cut off leaves its question, so the number of connections alone does not limit them.
const mostWaits = mostConnections

// daemon is the camp daemon, as the proxy speaks to it. It is safe for use by several goroutines at once.
type daemon struct {
	socket net.Conn
	// sending is held while a message is written.
	sending sync.Mutex

	mutex sync.Mutex
	// lastNumber is the number of the last question about a login.
	lastNumber int
	// waiting holds the questions without an answer, by their numbers.
	waiting map[int]loginWait
}

// loginWait is a question about a login that has no answer yet.
type loginWait struct {
	// answer has room for the answer, so that nobody need wait for it.
	answer chan program.WaitResult
	// places holds a value for each question of the tent.
	places chan struct{}
}

// say writes the message on a line of its own.
func (camp *daemon) say(message any) {
	line, err := json.Marshal(message)
	if err != nil {
		panic(err)
	}
	camp.sending.Lock()
	defer camp.sending.Unlock()
	// This fails when the daemon is gone, and then nobody is left to tell.
	_, _ = camp.socket.Write(append(line, '\n'))
}

// answerFirst says that the proxy is ready, or why it is not when err is not nil.
// commit is the one that the proxy was built from, and empty when that is not known.
func (camp *daemon) answerFirst(commit string, err error) {
	camp.say(program.ReadyMessage{Version: program.HelperVersion, Commit: form.OrNull(form.Bytes(commit)), Refusal: refusalOf(err)})
}

// answerServe says that the proxy serves the tent, or why it does not when err is not nil.
func (camp *daemon) answerServe(tent form.Bytes, err error) {
	camp.say(program.ServesMessage{Message: program.ServesKind, Tent: tent, Refusal: refusalOf(err)})
}

// refusalOf returns the text of err as it is written in a message, and nil when there is no error.
func refusalOf(err error) *form.Bytes {
	if err == nil {
		return nil
	}
	text := form.Bytes(err.Error())
	return &text
}

// report has the daemon write text in the file of faults.
// The text must hold no key, no header and no output of a program.
func (camp *daemon) report(text string) {
	camp.say(program.ReportMessage{Message: program.ReportKind, Text: form.Bytes(text)})
}

// waitForLogin waits until a login that has expired or cannot be read is renewed, or ctx is done.
// It returns what came of it.
// entry is the place of the login's entry among those of the tent.
// places holds a value for each question of the tent that has no answer.
func (camp *daemon) waitForLogin(ctx context.Context, tent string, entry int, places chan struct{}) program.WaitResult {
	select {
	case places <- struct{}{}:
	default:
		return program.StillRenewing
	}
	answer := make(chan program.WaitResult, 1)
	camp.mutex.Lock()
	camp.lastNumber++
	number := camp.lastNumber
	camp.waiting[number] = loginWait{answer: answer, places: places}
	camp.mutex.Unlock()
	camp.say(program.WaitMessage{Message: program.WaitKind, Number: number, Tent: form.Bytes(tent), Entry: entry})
	select {
	case result := <-answer:
		return result
	case <-ctx.Done():
		return program.StillRenewing
	}
}

// takeAnswer gives the daemon's answer to the one who waits for it.
func (camp *daemon) takeAnswer(message program.WaitedMessage) {
	camp.mutex.Lock()
	asked, isAsked := camp.waiting[message.Number]
	delete(camp.waiting, message.Number)
	camp.mutex.Unlock()
	if isAsked {
		<-asked.places
		asked.answer <- message.Result
	}
}
