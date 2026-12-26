// renewals.go says when the login files that live tents use are renewed, and lets requests wait for that.

package login

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Knatte18/tenter/internal/place"
)

// How often a login file is looked at and renewed.
const (
	lookPause = 10 * time.Second
	// tryPause is the time between the starts of two tries.
	tryPause = 30 * time.Second
	// longestTrying is how long tries that do not help follow each other so closely.
	longestTrying = 5 * time.Minute
	// restPause is the time between the starts of two tries after that.
	restPause = 5 * time.Minute
	// longestWait is how long a request waits for a renewal.
	longestWait = 30 * time.Second
	// waitPause is the time between two looks of a request that waits.
	waitPause = time.Second
)

// ErrStillRenewing means that the login file has not been renewed yet, and that it can help to ask again.
var ErrStillRenewing = errors.New("the login file is still being renewed")

// ErrNotRenewed means that tries to renew the login file have not helped.
var ErrNotRenewed = errors.New("the login file could not be renewed")

// Renewals has the login files of live tents renewed shortly before their keys expire.
// It is safe for use by several goroutines at once. Its fields must be set before the first use.
type Renewals struct {
	// Renew renews a login file, in which expires leads to the end of the key.
	// It returns what went wrong, and nothing when nothing did. The file can be renewed all the same.
	Renew func(file string, expires []string) string
	// Report writes a text for the user.
	Report func(text string)
	// Now returns the time that the ends of keys are compared with.
	Now func() time.Time
	// Guard calls work, and handles a panic in it.
	Guard func(work func())

	mutex sync.Mutex
	files map[string]*renewal
}

// renewal is a login file that at least one live tent uses.
// Its times are compared by the clock that stands still while the machine sleeps.
type renewal struct {
	all *Renewals
	job Job
	// stop ends the regular looks at the file.
	stop context.CancelFunc
	// tents is the number of tents that use the file.
	tents int

	isUnderWay bool
	// lastTry is when the last try began, and zero when there was none.
	lastTry time.Time
	// firstTry is when the first of the tries that have not helped began, and zero when there are none.
	firstTry time.Time
	// changed is closed, and replaced, when a try ends.
	changed chan struct{}
	// lastFault is what was reported last, and empty since the file was renewed.
	lastFault string
}

// keyOf tells the login file of a login, and the end of its key, from others.
func keyOf(login *place.Login) string {
	return login.File + "\x00" + strings.Join(login.Expires, "\x00")
}

// Use keeps the login files of the tent with the list given renewed until release is called.
func (all *Renewals) Use(list place.List) (release func()) {
	all.mutex.Lock()
	defer all.mutex.Unlock()
	if all.files == nil {
		all.files = map[string]*renewal{}
	}
	var used []string
	for _, entry := range list.Entries {
		if entry.Login == nil || entry.Login.Renew == nil || slices.Contains(used, keyOf(entry.Login)) {
			continue
		}
		key := keyOf(entry.Login)
		used = append(used, key)
		file, isUsed := all.files[key]
		if !isUsed {
			ctx, stop := context.WithCancel(context.Background())
			file = &renewal{all: all, job: Job{File: entry.Login.File, Expires: entry.Login.Expires}, stop: stop,
				changed: make(chan struct{})}
			all.files[key] = file
			go all.Guard(func() { file.keepLooking(ctx) })
		}
		file.tents++
	}
	return sync.OnceFunc(func() { all.release(used) })
}

// release lets go of the files with the keys given, for one tent.
func (all *Renewals) release(keys []string) {
	all.mutex.Lock()
	defer all.mutex.Unlock()
	for _, key := range keys {
		file := all.files[key]
		if file.tents--; file.tents == 0 {
			file.stop()
			delete(all.files, key)
		}
	}
}

// Wait returns when the key in the file of login has not expired, or when the file cannot be read.
// It gives ErrStillRenewing after half a minute, and ErrNotRenewed at once when tries have not helped for five minutes.
// A tent that uses the login must be live.
func (all *Renewals) Wait(ctx context.Context, login *place.Login) error {
	all.mutex.Lock()
	file, isUsed := all.files[keyOf(login)]
	all.mutex.Unlock()
	if !isUsed {
		return ErrStillRenewing
	}
	tooLong := time.After(longestWait)
	for {
		all.mutex.Lock()
		changed := file.changed
		all.mutex.Unlock()
		end, _, err := file.job.look(ctx, all.Now())
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil || end.After(all.Now()) {
			return nil
		}
		if file.renewWhenDue(ctx); file.hasGivenUp() {
			return ErrNotRenewed
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tooLong:
			return ErrStillRenewing
		case <-changed:
		case <-time.After(waitPause):
		}
	}
}

// keepLooking has the file renewed each time that is due, until ctx is done.
func (file *renewal) keepLooking(ctx context.Context) {
	looks := time.NewTicker(lookPause)
	defer looks.Stop()
	for {
		file.renewWhenDue(ctx)
		select {
		case <-ctx.Done():
			return
		case <-looks.C:
		}
	}
}

// hasGivenUp reports whether tries have not helped for so long that requests no longer wait for the next.
func (file *renewal) hasGivenUp() bool {
	file.all.mutex.Lock()
	defer file.all.mutex.Unlock()
	return !file.firstTry.IsZero() && time.Since(file.firstTry) >= longestTrying
}

// renewWhenDue starts a try when the key in the file ends soon, and the last try is not too recent.
// A file that cannot be read has nothing to renew.
func (file *renewal) renewWhenDue(ctx context.Context) {
	_, isDue, err := file.job.look(ctx, file.all.Now())
	if err != nil {
		return
	}
	file.all.mutex.Lock()
	defer file.all.mutex.Unlock()
	if file.isUnderWay {
		return
	}
	if !isDue {
		file.firstTry, file.lastFault = time.Time{}, ""
		return
	}
	pause := tryPause
	if !file.firstTry.IsZero() && time.Since(file.firstTry) >= longestTrying {
		pause = restPause
	}
	if !file.lastTry.IsZero() && time.Since(file.lastTry) < pause {
		return
	}
	file.isUnderWay, file.lastTry = true, time.Now()
	if file.firstTry.IsZero() {
		file.firstTry = file.lastTry
	}
	go file.all.Guard(file.try)
}

// try renews the file, and reports what went wrong when that is news.
func (file *renewal) try() {
	fault := file.all.Renew(file.job.File, file.job.Expires)
	file.all.mutex.Lock()
	isNews := fault != "" && fault != file.lastFault
	file.isUnderWay, file.lastFault = false, fault
	if fault == "" {
		file.firstTry = time.Time{}
	}
	close(file.changed)
	file.changed = make(chan struct{})
	file.all.mutex.Unlock()
	if isNews {
		file.all.Report(fault)
	}
}
