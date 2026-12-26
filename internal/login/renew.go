// renew.go runs the command that renews a login file, in a process of its own.
// That process holds the lock on the file until everything the command started has ended.

package login

import (
	"cmp"
	"context"
	"encoding/gob"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/tenter/internal/camp"
	"github.com/Knatte18/tenter/internal/place"
)

// argument is the first argument that makes tenter's own file renew a login file.
const argument = "renew-a-login"

// answerNumber is the number of the open file where the process that renews says what went wrong.
const answerNumber = 3

// renewBefore is how long before the end of its key a file is renewed.
const renewBefore = 3 * time.Minute

// Limits says how long a renew command may take. Time in which the machine sleeps does not count.
type Limits struct {
	// AskedAfter is when the command and what it started are asked to end.
	AskedAfter time.Duration
	// KilledAfter is how long after that they are killed.
	KilledAfter time.Duration
}

// Job is a login file to renew, for the live tents of one camp.
type Job struct {
	// CampFolder is the full path of the camp's folder in the runtime folder.
	CampFolder string
	// File is the looked-up path of the login file.
	File string
	// Expires leads to the end of the key in the file, one name for each level.
	Expires []string
}

// Run renews the file in a process that lives on when this one ends, and returns when that has ended.
// It returns what went wrong, and nothing when nothing did. The file can be renewed all the same.
// The text holds no part of a login.
func (job Job) Run() string {
	answers, theirs, err := os.Pipe()
	if err != nil {
		return job.notRenewed(err.Error())
	}
	defer answers.Close()
	// The path of the file could by now lead to another version of tenter.
	command := exec.Command("/proc/self/exe", append([]string{argument, job.CampFolder, job.File}, job.Expires...)...)
	command.Dir = "/"
	command.Env = []string{}
	command.ExtraFiles = []*os.File{theirs}
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	err = command.Start()
	theirs.Close()
	if err != nil {
		return job.notRenewed(err.Error())
	}
	var said string
	unsaid := gob.NewDecoder(answers).Decode(&said)
	ended := command.Wait()
	if unsaid != nil {
		return job.notRenewed(fmt.Sprintf("the process that renews it ended without a reason: %v", ended))
	}
	return said
}

// notRenewed returns the text that the file is not renewed for the reason given.
func (job Job) notRenewed(reason string) string {
	return "the login file " + job.File + " is not renewed: " + reason
}

// RunWhenAsked renews a login file when arguments ask for that, and never returns then.
// arguments are all those of this process, with its own file first.
func RunWhenAsked(arguments []string, limits Limits) {
	const fewest = 5
	if len(arguments) < fewest || arguments[1] != argument {
		return
	}
	syscall.CloseOnExec(answerNumber)
	job := Job{CampFolder: arguments[2], File: arguments[3], Expires: arguments[4:]}
	said := job.renew(limits)
	// Whoever asked can have ended, and then nobody is left to tell.
	_ = gob.NewEncoder(os.NewFile(answerNumber, "answers")).Encode(said)
	os.Exit(0)
}

// renew renews the file in this process, unless that is done already, and returns what Run does.
func (job Job) renew(limits Limits) string {
	if err := TurnOffCoreDumps(); err != nil {
		return job.notRenewed("core dumps cannot be turned off: " + err.Error())
	}
	// What the command leaves behind becomes a child of this process, also when it has a session of its own.
	if err := unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0); err != nil {
		return job.notRenewed("its processes cannot be kept track of: " + err.Error())
	}
	camps := camp.Camps{Folder: filepath.Dir(job.CampFolder)}
	lock, err := camps.LockLogin(job.File)
	if err != nil {
		return job.notRenewed(err.Error())
	}
	defer lock.Release()
	before, isDue, err := job.look(context.Background(), time.Now())
	if err != nil {
		return job.notRenewed(err.Error())
	}
	if !isDue {
		return ""
	}
	writers, chosen, err := job.choose(camps)
	if err != nil {
		return job.notRenewed(err.Error())
	}
	if chosen.command == nil {
		if len(chosen.old) == 0 {
			// The last tent that uses the file has ended.
			return ""
		}
		return job.notRenewed("no live tent has the settled login" + chosen.oldText())
	}
	program, err := CheckProgram(chosen.command, chosen.outsidePath, writers)
	if err != nil {
		return job.notRenewed(err.Error() + chosen.oldText())
	}
	path, takenOut := cleanPath(chosen.outsidePath, writers)
	environment := []string{"HOME=" + chosen.home, "PATH=" + path}
	for _, variable := range chosen.environment {
		environment = append(environment, variable.Name+"="+variable.Value)
	}
	removal, err := runToEnd(camps.Folder, program, chosen.command[1:], environment, limits)
	if err != nil {
		return job.notRenewed(errors.Join(err, removal).Error() + chosen.oldText())
	}
	var left string
	if removal != nil {
		left = "the folder of the renew command could not be removed: " + removal.Error()
	}
	now := time.Now()
	after, _, err := job.look(context.Background(), now)
	if err == nil && after.After(before) && after.After(now) {
		return left
	}
	return job.noLaterEnd(takenOut, left) + chosen.oldText()
}

// noLaterEnd returns the text that the renew command ran and the file did not get a later end.
// takenOut names the folders that the command did not get in its PATH, and also is a further fault or empty.
func (job Job) noLaterEnd(takenOut []string, also string) string {
	said := "the login file " + job.File + " did not get a later end from its renew command"
	if len(takenOut) > 0 {
		said += "; these folders were taken out of its PATH: " + strings.Join(takenOut, "; ")
	}
	if also != "" {
		said += "; " + also
	}
	return said
}

// look returns the end of the key in the file, and whether the file is to be renewed at the time now.
// The end is zero when the file does not tell it.
func (job Job) look(ctx context.Context, now time.Time) (end time.Time, isDue bool, err error) {
	read, err := Read(ctx, job.File)
	if err != nil {
		return time.Time{}, false, err
	}
	end, _ = read.End(job.Expires)
	return end, end.Sub(now) <= renewBefore, nil
}

// choice is what a renew command is run with. It has no command when no live tent has the settled login.
type choice struct {
	command     []string
	home        string
	outsidePath string
	environment []place.Variable
	// old names the live tents of the camp whose login for the file is not the settled one.
	old []string
}

// oldText names the tents in old as the end of a text, and is empty when there are none.
func (chosen choice) oldText() string {
	if len(chosen.old) == 0 {
		return ""
	}
	return "; these tents have an old login for it, which is not renewed: " + strings.Join(chosen.old, "; ")
}

// choose returns what the newest live tent of the camp with the settled login says about renewing the file.
// writers are the live tents of every camp.
func (job Job) choose(camps camp.Camps) (writers []Writer, chosen choice, err error) {
	tents, err := camps.AllLiveTents()
	if err != nil {
		return nil, choice{}, err
	}
	writers, unknown := WritersOf(tents)
	if len(unknown) > 0 {
		return nil, choice{}, fmt.Errorf("%s, does not say where its agent can write, "+
			"so nothing is renewed until you start it again", unknown[0].Describe())
	}
	content, err := camp.SettledIn(job.CampFolder)
	if err != nil {
		return nil, choice{}, err
	}
	settled, err := place.DecodeLogins(content)
	if err != nil {
		return nil, choice{}, err
	}
	own := slices.DeleteFunc(slices.Clone(writers), func(writer Writer) bool { return writer.Tent.CampFolder != job.CampFolder })
	slices.SortFunc(own, func(a, b Writer) int {
		return cmp.Or(cmp.Compare(b.Tent.Started, a.Tent.Started), cmp.Compare(b.Tent.FirstProcessStart, a.Tent.FirstProcessStart))
	})
	for _, writer := range own {
		login, uses := job.settledIn(writer.List, settled)
		if uses && login == nil {
			chosen.old = append(chosen.old, writer.Tent.Describe())
		} else if uses && chosen.command == nil {
			chosen.command, chosen.home, chosen.outsidePath = login.Renew, writer.List.Home, writer.List.OutsidePath
			chosen.environment = login.RenewEnvironment
		}
	}
	return writers, chosen, nil
}

// settledIn returns the login that list has for the file, when it is written as in settled, and nil otherwise.
// uses is false when list has no login that is renewed in that file.
func (job Job) settledIn(list place.List, settled place.WrittenLogins) (login *place.Login, uses bool) {
	for _, entry := range list.Entries {
		if entry.Login == nil || entry.Login.Renew == nil || entry.Login.File != job.File ||
			!slices.Equal(entry.Login.Expires, job.Expires) {
			continue
		}
		uses = true
		address := fmt.Sprintf("%s:%d", entry.Host, entry.Port)
		written := slices.DeleteFunc(slices.Clone(list.Logins), func(one place.WrittenLogin) bool { return one.Address != address })
		if len(written) > 0 && len(written.NotIn(settled)) == 0 {
			return entry.Login, true
		}
	}
	return nil, uses
}

// runToEnd runs program with arguments and nothing but environment, in an empty folder in runtimeFolder.
// It returns when the program and everything it started have ended, and err is nil whatever they ended with.
// removal is why the folder could not be removed afterwards, and nil when it was.
// This process must have no other children.
func runToEnd(runtimeFolder, program string, arguments, environment []string, limits Limits) (removal, err error) {
	folder, err := os.MkdirTemp(runtimeFolder, "renew-")
	if err != nil {
		return nil, err
	}
	defer func() { removal = os.RemoveAll(folder) }()
	nothing, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	defer nothing.Close()
	// The os package would wait for the program by itself, and so take its end away from the wait for all of them.
	_, err = syscall.ForkExec(program, append([]string{program}, arguments...), &syscall.ProcAttr{
		Dir: folder, Env: environment, Files: []uintptr{nothing.Fd(), nothing.Fd(), nothing.Fd()}})
	if err != nil {
		return nil, fmt.Errorf("%s cannot be started: %w", program, err)
	}
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		for {
			if _, err := syscall.Wait4(-1, nil, 0, nil); err != nil && !errors.Is(err, syscall.EINTR) {
				return
			}
		}
	}()
	select {
	case <-ended:
		return nil, nil
	case <-time.After(limits.AskedAfter):
	}
	// The signal to go on comes last, since a process that is stopped acts on no other.
	// A process that cannot be signalled keeps the lock until it ends, and there is nothing else to do about it.
	_ = camp.SignalDescendants(syscall.SIGTERM, syscall.SIGCONT)
	next := limits.KilledAfter
	for {
		// A process that starts others while it is killed can leave some, so this goes on until none is left.
		const pause = 100 * time.Millisecond
		select {
		case <-ended:
			return nil, nil
		case <-time.After(next):
			_ = camp.SignalDescendants(syscall.SIGKILL)
			next = pause
		}
	}
}
