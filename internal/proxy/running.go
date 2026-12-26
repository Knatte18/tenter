// running.go keeps count of the calls of a handler that have not returned, so that their end can be waited for.

package proxy

import (
	"net/http"
	"sync"
)

// runningCalls counts the calls of a handler that have not returned. Its zero value has none,
// and it is safe for use by several goroutines at once.
type runningCalls struct {
	mutex sync.Mutex
	// isWaitedFor is true when no more calls are taken. running grows only while mutex is held and it is false.
	isWaitedFor bool
	running     sync.WaitGroup
}

// count returns a handler that does as handler does, and cuts off each request that comes after wait is called.
func (calls *runningCalls) count(handler http.Handler) http.Handler {
	return http.HandlerFunc(func(to http.ResponseWriter, request *http.Request) {
		if !calls.begin() {
			panic(http.ErrAbortHandler)
		}
		defer calls.running.Done()
		handler.ServeHTTP(to, request)
	})
}

// begin adds a call to those that run, and reports whether it is taken.
func (calls *runningCalls) begin() bool {
	calls.mutex.Lock()
	defer calls.mutex.Unlock()
	if calls.isWaitedFor {
		return false
	}
	calls.running.Add(1)
	return true
}

// wait takes no more calls, and returns when each that was taken has returned.
func (calls *runningCalls) wait() {
	calls.mutex.Lock()
	calls.isWaitedFor = true
	calls.mutex.Unlock()
	calls.running.Wait()
}
