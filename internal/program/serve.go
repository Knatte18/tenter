// serve.go serves the live tents of the camp: it gives each part its sockets in each tent's folder, until the tent ends.

package program

import (
	"context"
	"errors"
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

// errEnding means that the daemon serves no new tent, since it is about to end.
var errEnding = errors.New("the daemon is ending")

// served holds the tents that the daemon serves. It is safe for use by several goroutines at once.
type served struct {
	camps      camp.Camps
	campFolder string
	parts      []Part
	faults     faultFile
	renewals   *login.Renewals
	// requests is the camp's own socket.
	requests net.Listener

	mutex sync.Mutex
	// tents holds what ends the serving of each tent, by the tent's name, and is nil when the daemon is ending.
	tents map[string]func()
	// serving counts the calls of Serve that have not returned. It grows only while mutex is held and tents is not nil.
	serving sync.WaitGroup
}

// beginServing starts the parts, serves the live tents of the camp at place, and answers requests to serve more.
// The program at the path renewer renews the login files, and environment holds the variables that the parts are given.
func beginServing(at Place, renewer string, parts []Part, environment []string, faults faultFile) (*served, error) {
	// The file stays open until the process ends, since another version can take its place on the disk.
	opened, err := os.Open(renewer)
	if err != nil {
		return nil, err
	}
	all := &served{
		camps:      camp.Camps{Folder: filepath.Dir(at.CampFolder)},
		campFolder: at.CampFolder,
		parts:      parts,
		faults:     faults,
		tents:      map[string]func(){},
	}
	all.renewals = &login.Renewals{
		Renew: func(file string, expires []string) string {
			return login.Job{Program: opened, CampFolder: at.CampFolder, File: file, Expires: expires}.Run()
		},
		Report: faults.write,
		Now:    time.Now,
		Guard:  all.guard,
	}
	given := Given{Environment: environment, CampFolder: at.CampFolder, Records: faults.records,
		WaitForLogin: all.renewals.Wait, Report: faults.write}
	for started, part := range parts {
		if err := part.Start(given); err != nil {
			stopParts(parts[:started])
			return nil, err
		}
	}
	if all.requests, err = listenAt(filepath.Join(at.CampFolder, campSocket)); err != nil {
		stopParts(parts)
		return nil, err
	}
	if err := all.camps.HoldTents(at.CampFolder, all.serve); err != nil {
		faults.write("some live tents have no network, and must be started again: " + err.Error())
	}
	go all.guard(func() { all.answerRequests(all.requests) })
	return all, nil
}

// serve serves a held tent until it ends, and lets go of it then. A tent that is served already stays so.
func (all *served) serve(held *camp.HeldTent) error {
	all.mutex.Lock()
	defer all.mutex.Unlock()
	if all.tents == nil {
		held.Release()
		return errEnding
	}
	if _, isServed := all.tents[held.Name]; isServed {
		held.Release()
		return nil
	}
	list, err := place.Decode(held.List)
	if err != nil {
		held.Release()
		return err
	}
	listeners, err := all.listenFor(list, held.SocketFolder)
	if err != nil {
		held.Release()
		return err
	}
	ended, end := context.WithCancel(context.Background())
	release := all.renewals.Use(list)
	all.tents[held.Name] = func() {
		end()
		release()
		closeAll(slices.Concat(listeners...))
	}
	tent := Tent{List: list, Bwrap: held.Bwrap, Git: held.Git}
	for i, part := range all.parts {
		all.serving.Go(func() { all.guard(func() { part.Serve(ended, tent, listeners[i]) }) })
	}
	go all.guard(func() {
		if err := held.WaitForEnd(); err != nil {
			all.faults.write("a tent lost its network: " + err.Error())
		}
		all.forget(held.Name)
	})
	return nil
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
	defer all.mutex.Unlock()
	if end, isServed := all.tents[name]; isServed {
		end()
		delete(all.tents, name)
	}
}

// end stops serving every tent, and returns when each part has stopped.
func (all *served) end() {
	all.requests.Close()
	all.mutex.Lock()
	for _, end := range all.tents {
		end()
	}
	all.tents = nil
	all.mutex.Unlock()
	all.serving.Wait()
	stopParts(all.parts)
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
