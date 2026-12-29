// renew.go has a login file renewed by the Rust program, in a process of its own.

package login

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/Knatte18/tenter/internal/form"
)

// renewWord is the first argument that makes the Rust program renew a login file.
const renewWord = "renew-a-login"

// renewBefore is how long before the end of its key a file is renewed.
const renewBefore = 3 * time.Minute

// Job is a login file to renew, for the live tents of one camp.
type Job struct {
	// Program is the open file of the Rust program.
	Program *os.File
	// CampFolder is the full path of the camp's folder in the runtime folder.
	CampFolder string
	// File is the looked-up path of the login file.
	File string
	// Expires leads to the end of the key in the file, one name for each level.
	Expires []string
}

// answer says how a renewal went.
type answer struct {
	// Fault is what went wrong, and nil when nothing did. The file can be renewed all the same.
	Fault *form.Bytes `json:"fault"`
}

// Run renews the file in a process that lives on when this one ends, and returns when that has ended.
// It returns what went wrong, and nothing when nothing did. The file can be renewed all the same.
// The text holds no part of a login.
func (job Job) Run() string {
	// The path of the file could by now lead to another version of the program.
	// The first of the files that are handed over gets the number after those of input, output and errors.
	command := exec.Command("/proc/self/fd/3", append([]string{renewWord, job.CampFolder, job.File}, job.Expires...)...)
	command.Args[0] = filepath.Base(job.Program.Name())
	command.Dir = "/"
	command.Env = []string{}
	command.ExtraFiles = []*os.File{job.Program}
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	var written, said bytes.Buffer
	command.Stdout, command.Stderr = &written, &said
	if err := command.Run(); err != nil {
		return job.notRenewed(whyNotAnswered(err, said.String()))
	}
	var read answer
	err := json.Unmarshal(written.Bytes(), &read)
	if err == nil {
		err = form.Check(written.Bytes(), read)
	}
	if err != nil {
		return job.notRenewed("the process that renews it gave an answer that cannot be read: " + err.Error())
	}
	return string(form.OrZero(read.Fault))
}

// whyNotAnswered returns why the process that renews a file gave no answer.
// The process failed with err, and said is what it wrote as its errors.
func whyNotAnswered(err error, said string) string {
	// Only a process that ends with this code has written a reason for the user.
	const refused = 125
	var ended *exec.ExitError
	reason, isReason := strings.CutPrefix(strings.TrimSpace(said), "tenter: error: ")
	if errors.As(err, &ended) && ended.ExitCode() == refused && isReason {
		return reason
	}
	return "the process that renews it ended without a reason: " + err.Error()
}

// notRenewed returns the text that the file is not renewed for the reason given.
func (job Job) notRenewed(reason string) string {
	return "the login file " + job.File + " is not renewed: " + reason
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
