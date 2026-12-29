// serve.go has the helpers of the daemon serve the live tents of the camp, until each tent ends.

package program

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/Knatte18/tenter/internal/camp"
	"github.com/Knatte18/tenter/internal/login"
	"github.com/Knatte18/tenter/internal/place"
)

// The names of the helpers, as the user reads them.
const (
	guardName = "guard-git"
	proxyName = "tenter-proxy"
)

var (
	// errEnding means that the daemon serves no new tent, since it is about to end.
	errEnding = errors.New("the daemon is ending")
	// errTentEnded means that a tent ended before it could be served.
	errTentEnded = errors.New("the tent has ended")
)

// served holds the tents that the daemon serves, and what serves them.
// It is safe for use by several goroutines at once.
type served struct {
	camps      camp.Camps
	campFolder string
	faults     faultFile
	renewals   *login.Renewals
	// requests is the camp's own socket.
	requests net.Listener

	// helpers does not change once the daemon serves.
	helpers []*helper
	// endWait is how long the helpers have to end.
	endWait time.Duration
	// failed gets the reason of each helper that fails, and has room for all of them.
	failed chan string

	mutex sync.Mutex
	// tents holds the tents that are served or about to be, by name, and is nil when the daemon is ending.
	tents map[string]*servedTent
}

// servedTent is a tent that the daemon serves or is about to serve.
type servedTent struct {
	held *camp.HeldTent
	list place.List
	// ended is done when the serving of the tent is closed, which end does.
	ended context.Context
	end   context.CancelFunc
	// release ends the renewing of the tent's logins.
	release func()

	completing sync.Once
	// refusal is why the tent is not served, and is set by completing.
	refusal error
	// helpers holds those that serve the tent, and is set by completing.
	helpers []*helper
}

// close ends the waits for the tent's logins and the renewing of them.
func (tent *servedTent) close() {
	tent.end()
	tent.release()
}

// beginServing starts the helpers, and has them serve the live tents of the camp at place.
// It also answers requests to serve more.
// held is that camp.
// environment holds the variables that the camp was started with.
// ctx is done when the daemon is asked to end, and no wait goes on after that.
// The caller must be locked to a thread that lives for as long as the daemon serves.
func beginServing(ctx context.Context, at Place, settings Settings, environment []string,
	held *heldCamp, faults faultFile) (*served, error) {
	// The file stays open until the process ends, since another version can take its place on the disk.
	renewer, err := os.Open(settings.Renewer)
	if err != nil {
		return nil, err
	}
	all := &served{
		camps:      camp.Camps{Folder: filepath.Dir(at.CampFolder)},
		campFolder: at.CampFolder,
		faults:     faults,
		endWait:    settings.Waits.End,
		tents:      map[string]*servedTent{},
	}
	all.renewals = &login.Renewals{
		Renew: func(file string, expires []string) string {
			return login.Job{Program: renewer, CampFolder: at.CampFolder, File: file, Expires: expires}.Run()
		},
		Report: faults.write,
		Now:    time.Now,
		Guard:  all.guard,
	}
	if err := all.startHelpers(ctx, all.kindsOfHelpers(at, settings, environment), settings.Waits, held.lock.File()); err != nil {
		all.end()
		return nil, err
	}
	if all.requests, err = ListenAt(filepath.Join(at.CampFolder, campSocket)); err != nil {
		all.end()
		return nil, err
	}
	if err := all.serveLiveTents(ctx); err != nil {
		all.end()
		return nil, err
	}
	go all.guard(func() { all.answerRequests(ctx, all.requests) })
	return all, nil
}

// kindsOfHelpers returns what helpers the daemon of the camp at place has.
// environment holds the variables that the camp was started with.
func (all *served) kindsOfHelpers(at Place, settings Settings, environment []string) []helperKind {
	inCamp := func(command []string) []string { return slices.Concat(command, []string{at.CampFolder, at.Records}) }
	return []helperKind{
		{name: guardName, command: inCamp(settings.Guard), environment: environment, askToServe: askGuard},
		{name: proxyName, command: inCamp(settings.Proxy), askToServe: askProxy, waitForLogin: all.waitForLogin},
	}
}

// startHelpers starts a helper of each of kinds, with the lock of the camp, and waits until all are ready.
// The caller must be locked to a thread that lives as long as the helpers should.
func (all *served) startHelpers(ctx context.Context, kinds []helperKind, waits Waits, lock *os.File) error {
	all.failed = make(chan string, len(kinds))
	for _, kind := range kinds {
		one, err := startHelper(kind, lock, waits, all.faults.write, all.guard)
		if err != nil {
			return fmt.Errorf("start its helper %s: %w", kind.name, err)
		}
		all.helpers = append(all.helpers, one)
		go all.guard(func() { all.failed <- helperFailed(one, <-one.failed).Error() })
	}
	for _, one := range all.helpers {
		if err := one.waitUntilReady(ctx); err != nil {
			return fmt.Errorf("its helper %s is not ready: %w", one.kind.name, err)
		}
	}
	return nil
}

// helperFailed says which helper failed, and for what reason.
func helperFailed(one *helper, reason error) error {
	return fmt.Errorf("its helper %s failed: %w", one.kind.name, reason)
}

// serveLiveTents serves the camp's live tents, and writes in the file of faults which of them cannot be served.
// It returns an error when a helper has failed by then, or ctx is done.
func (all *served) serveLiveTents(ctx context.Context) error {
	var begun []*servedTent
	notBegun := all.camps.HoldTents(all.campFolder, func(held *camp.HeldTent) error {
		tent, err := all.beginTent(held)
		if err == nil {
			begun = append(begun, tent)
		}
		return err
	})
	refusals := make([]error, len(begun))
	var asking sync.WaitGroup
	for i, tent := range begun {
		asking.Go(func() {
			all.guard(func() {
				if err := all.serve(ctx, tent); err != nil && !errors.Is(err, errTentEnded) {
					refusals[i] = fmt.Errorf("the tent in %s: %w", filepath.Dir(tent.held.SocketFolder), err)
				}
			})
		})
	}
	asking.Wait()
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, one := range all.helpers {
		select {
		case <-one.down:
			return helperFailed(one, one.failure)
		default:
		}
	}
	if err := errors.Join(notBegun, errors.Join(refusals...)); err != nil {
		all.faults.write("some live tents have no network, and must be started again: " + err.Error())
	}
	return nil
}

// beginTent records a held tent as being served.
// It returns the record that there is when the tent has one, and lets go of held then, as it does after an error.
func (all *served) beginTent(held *camp.HeldTent) (*servedTent, error) {
	all.mutex.Lock()
	defer all.mutex.Unlock()
	if all.tents == nil {
		held.Release()
		return nil, errEnding
	}
	if tent, isKnown := all.tents[held.Name]; isKnown {
		held.Release()
		return tent, nil
	}
	list, err := place.Decode(held.List)
	if err != nil {
		held.Release()
		return nil, err
	}
	ended, end := context.WithCancel(context.Background())
	tent := &servedTent{held: held, list: list, ended: ended, end: end, release: all.renewals.Use(list)}
	all.tents[held.Name] = tent
	return tent, nil
}

// serve serves a tent that is begun, until it ends, and returns once it is served or cannot be.
// Every call for the same tent has the same result.
func (all *served) serve(ctx context.Context, tent *servedTent) error {
	tent.completing.Do(func() { tent.refusal = all.complete(ctx, tent) })
	return tent.refusal
}

// complete has the helpers serve a tent that is begun, and forgets the tent when it ends.
// After an error the tent is not served.
func (all *served) complete(ctx context.Context, tent *servedTent) error {
	err := all.askHelpers(ctx, tent)
	if err == nil {
		var hasEnded bool
		if hasEnded, err = tent.held.HasEnded(); err == nil && hasEnded {
			err = errTentEnded
		}
	}
	all.mutex.Lock()
	isEnding := all.tents == nil || ctx.Err() != nil
	if err == nil && !isEnding {
		all.mutex.Unlock()
		go all.guard(func() { all.forgetWhenEnded(tent) })
		return nil
	}
	// A daemon that is ending closes every tent that it has a record of.
	if !isEnding {
		delete(all.tents, tent.held.Name)
		tent.close()
	}
	all.mutex.Unlock()
	for _, one := range tent.helpers {
		one.forget(tent.held.Name)
	}
	tent.held.Release()
	if isEnding {
		return errEnding
	}
	return err
}

// askHelpers asks every helper to serve the tent, and returns when each has answered or cannot.
// It records in tent which of them serve it.
func (all *served) askHelpers(ctx context.Context, tent *servedTent) error {
	asked := helperTent{name: tent.held.Name, socketFolder: tent.held.SocketFolder,
		bwrap: tent.held.Bwrap, git: tent.held.Git, list: tent.list}
	refusals := make([]error, len(all.helpers))
	var answers sync.WaitGroup
	for i, one := range all.helpers {
		answers.Go(func() { all.guard(func() { refusals[i] = one.serve(ctx, asked) }) })
	}
	answers.Wait()
	for i, one := range all.helpers {
		if refusals[i] == nil {
			tent.helpers = append(tent.helpers, one)
		}
	}
	return errors.Join(refusals...)
}

// waitForLogin waits until the login of an entry of the tent called name is renewed, and returns what came of it.
// entry is the place of the entry in the tent's list, and the error says that there is none with such a login there.
func (all *served) waitForLogin(name string, entry int) (WaitResult, error) {
	all.mutex.Lock()
	tent, isServed := all.tents[name]
	all.mutex.Unlock()
	if !isServed {
		// The question can have been on its way when the tent ended.
		return StillRenewing, nil
	}
	if entry < 0 || entry >= len(tent.list.Entries) {
		return "", errors.New("it asked about an entry that the tent has not")
	}
	asked := tent.list.Entries[entry].Login
	if asked == nil || asked.Renew == nil {
		return "", errors.New("it asked about an entry without a login that is renewed")
	}
	err := all.renewals.Wait(tent.ended, asked)
	switch {
	case err == nil:
		return Renewed, nil
	case errors.Is(err, login.ErrNotRenewed):
		return NotRenewed, nil
	}
	return StillRenewing, nil
}

// forgetWhenEnded waits for the end of a tent that is served, and stops serving it.
func (all *served) forgetWhenEnded(tent *servedTent) {
	if err := tent.held.WaitForEnd(); err != nil {
		all.faults.write("a tent lost its network: " + err.Error())
	}
	all.mutex.Lock()
	// A daemon that is ending has closed the tent already.
	isServed := all.tents != nil
	if isServed {
		tent.close()
		delete(all.tents, tent.held.Name)
	}
	all.mutex.Unlock()
	if isServed {
		for _, one := range tent.helpers {
			one.forget(tent.held.Name)
		}
	}
}

// end stops serving every tent, and returns when each helper is gone.
func (all *served) end() {
	if all.requests != nil {
		all.requests.Close()
	}
	all.mutex.Lock()
	for _, tent := range all.tents {
		tent.close()
	}
	all.tents = nil
	all.mutex.Unlock()
	endHelpers(all.helpers, all.endWait)
}

// guard calls work, and ends the daemon with a line in the file of faults when work panics.
func (all *served) guard(work func()) {
	defer func() {
		if caught := recover(); caught != nil {
			all.faults.write(endedByPanic + DescribePanic(caught))
			os.Exit(exitFailed)
		}
	}()
	work()
}
