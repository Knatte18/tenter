// serve.go serves the live tents of the camp, with the helpers and the parts of the daemon, until each tent ends.
// Each part has its sockets in each tent's folder.

package program

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/Knatte18/tenter/internal/camp"
	"github.com/Knatte18/tenter/internal/login"
	"github.com/Knatte18/tenter/internal/place"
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
	parts      []Part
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
	// serving counts the calls of Serve that have not returned. It grows only while mutex is held and tents is not nil.
	serving sync.WaitGroup
}

// servedTent is a tent that the daemon serves or is about to serve.
type servedTent struct {
	held *camp.HeldTent
	list place.List
	// listeners holds those of each part, in the order of the parts.
	listeners [][]net.Listener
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

// close ends what the parts have of the tent. It must be called only once.
func (tent *servedTent) close() {
	tent.end()
	tent.release()
	closeAll(slices.Concat(tent.listeners...))
}

// beginServing starts the parts and the helpers, and serves the live tents of the camp at place.
// It also answers requests to serve more.
// held is that camp.
// environment holds the variables that the helpers are given.
// ctx is done when the daemon is asked to end, and no wait goes on after that.
// The caller must be locked to a thread that lives for as long as the daemon serves.
func beginServing(ctx context.Context, at Place, settings Settings, parts []Part, environment []string,
	held *heldCamp, faults faultFile) (*served, error) {
	// The file stays open until the process ends, since another version can take its place on the disk.
	opened, err := os.Open(settings.Program)
	if err != nil {
		return nil, err
	}
	all := &served{
		camps:      camp.Camps{Folder: filepath.Dir(at.CampFolder)},
		campFolder: at.CampFolder,
		parts:      parts,
		faults:     faults,
		endWait:    settings.Waits.End,
		failed:     make(chan string, len(settings.Helpers)),
		tents:      map[string]*servedTent{},
	}
	all.renewals = &login.Renewals{
		Renew: func(file string, expires []string) string {
			return login.Job{Program: opened, CampFolder: at.CampFolder, File: file, Expires: expires}.Run()
		},
		Report: faults.write,
		Now:    time.Now,
		Guard:  all.guard,
	}
	given := Given{CampFolder: at.CampFolder, Records: faults.records,
		WaitForLogin: all.renewals.Wait, Report: faults.write}
	for started, part := range parts {
		if err := part.Start(given); err != nil {
			stopParts(parts[:started])
			return nil, err
		}
	}
	if err := all.startHelpers(ctx, at, settings, environment, held.lock.File()); err != nil {
		all.end()
		return nil, err
	}
	if all.requests, err = listenAt(filepath.Join(at.CampFolder, campSocket)); err != nil {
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

// startHelpers starts the helpers of the camp at place, each with the lock of the camp, and waits until all are ready.
// The caller must be locked to a thread that lives as long as the helpers should.
func (all *served) startHelpers(ctx context.Context, at Place, settings Settings, environment []string,
	lock *os.File) error {
	for _, word := range settings.Helpers {
		command := exec.Command(settings.Program, word, at.CampFolder, at.Records)
		one, err := startHelper(command, lock, environment, settings.Waits, all.faults.write, all.guard)
		if err != nil {
			return fmt.Errorf("start its helper %s: %w", word, err)
		}
		all.helpers = append(all.helpers, one)
		go all.guard(func() { all.failed <- helperFailed(one, <-one.failed).Error() })
	}
	for _, one := range all.helpers {
		if err := one.waitUntilReady(ctx); err != nil {
			return fmt.Errorf("its helper %s is not ready: %w", one.command.Args[1], err)
		}
	}
	return nil
}

// helperFailed says which helper failed, and for what reason.
func helperFailed(one *helper, reason error) error {
	return fmt.Errorf("its helper %s failed: %w", one.command.Args[1], reason)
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

// beginTent listens for the parts on the sockets of a held tent, and records it as being served.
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
	listeners, err := all.listenFor(list, held.SocketFolder)
	if err != nil {
		held.Release()
		return nil, err
	}
	ended, end := context.WithCancel(context.Background())
	tent := &servedTent{held: held, list: list, listeners: listeners, ended: ended, end: end,
		release: all.renewals.Use(list)}
	all.tents[held.Name] = tent
	return tent, nil
}

// serve serves a tent that is begun, until it ends, and returns once it is served or cannot be.
// Every call for the same tent has the same result.
func (all *served) serve(ctx context.Context, tent *servedTent) error {
	tent.completing.Do(func() { tent.refusal = all.complete(ctx, tent) })
	return tent.refusal
}

// complete has the helpers serve a tent that is begun, and then the parts. After an error the tent is not served.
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
		all.beginParts(tent)
		all.mutex.Unlock()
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

// beginParts has each part serve the tent, and forgets the tent when it ends.
// The caller must hold mutex, and tents must not be nil.
func (all *served) beginParts(tent *servedTent) {
	given := Tent{List: tent.list}
	for i, part := range all.parts {
		all.serving.Go(func() { all.guard(func() { part.Serve(tent.ended, given, tent.listeners[i]) }) })
	}
	go all.guard(func() {
		if err := tent.held.WaitForEnd(); err != nil {
			all.faults.write("a tent lost its network: " + err.Error())
		}
		all.forget(tent.held.Name)
	})
}

// listenFor listens in folder on the sockets that each part has for the tent of list.
// It returns the listeners of each part, in the order of the parts.
func (all *served) listenFor(list place.List, folder string) ([][]net.Listener, error) {
	listeners := make([][]net.Listener, len(all.parts))
	for i, part := range all.parts {
		for _, name := range part.SocketNames(list) {
			listener, err := listenAt(filepath.Join(folder, name))
			if err != nil {
				closeAll(slices.Concat(listeners...))
				return nil, err
			}
			listeners[i] = append(listeners[i], listener)
		}
	}
	return listeners, nil
}

// closeAll closes the listeners.
func closeAll(listeners []net.Listener) {
	for _, listener := range listeners {
		listener.Close()
	}
}

// forget stops serving the tent called name.
func (all *served) forget(name string) {
	all.mutex.Lock()
	tent, isServed := all.tents[name]
	if isServed {
		tent.close()
		delete(all.tents, name)
	}
	all.mutex.Unlock()
	if isServed {
		for _, one := range tent.helpers {
			one.forget(name)
		}
	}
}

// end stops serving every tent, and returns when each part has stopped and each helper is gone.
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
	var helpers sync.WaitGroup
	helpers.Go(func() { all.guard(func() { endHelpers(all.helpers, all.endWait) }) })
	all.serving.Wait()
	stopParts(all.parts)
	helpers.Wait()
}

// stopParts stops the parts, one after the other.
func stopParts(parts []Part) {
	for _, part := range parts {
		part.Stop()
	}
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
