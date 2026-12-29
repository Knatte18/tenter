// Package program starts the camp daemon, and asks it to serve a new tent.
// Each camp has one in the background for as long as the camp is started. The daemon itself is a program in Rust.
// The package also holds what the proxy, which helps the daemon, shares with it:
// the messages between the two, how the proxy becomes a helper, and how files in .tenter are opened.
package program

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"

	"github.com/Knatte18/tenter/internal/form"
)

// argument is the first argument that asks the program in Rust to be a camp daemon.
const argument = "camp-daemon"

// Place says which camp a daemon belongs to.
type Place struct {
	// CampFolder is the full path of the camp's folder in the runtime folder.
	CampFolder string
	// Records is the full path of the .tenter folder of the camp's project.
	Records string
}

// variables is what the daemon is told as data, since it has no variables of its own.
type variables struct {
	// Environment holds those that the camp is started with, each as NAME=value.
	Environment []form.Bytes `json:"environment"`
}

// answer is what the daemon says once to the one who started it, and to each request to serve a tent.
type answer struct {
	Serves bool `json:"serves"`
	// Reason says why the daemon does not serve, and is empty when it does.
	Reason string `json:"reason"`
}

// Start starts the camp daemon at place, and returns when it serves the camp's live tents.
// file is the full path of the program in Rust.
// environment holds variables for the git guard, each as NAME=value. The daemon itself has none.
// The daemon lives on when this process ends. After an error there is none.
// The camp must have no other daemon.
func Start(file string, place Place, environment []string) error {
	told, err := json.Marshal(variables{Environment: form.Texts(environment)})
	if err != nil {
		return err
	}
	answers, theirAnswers, err := os.Pipe()
	if err != nil {
		return err
	}
	defer answers.Close()
	theirVariables, ourVariables, err := os.Pipe()
	if err != nil {
		theirAnswers.Close()
		return err
	}
	command := exec.Command(file, argument, place.CampFolder, place.Records)
	command.Dir = "/"
	// Variables such as LD_PRELOAD would change what the daemon does.
	command.Env = []string{}
	// The daemon finds them under the numbers 3 and 4.
	command.ExtraFiles = []*os.File{theirAnswers, theirVariables}
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	err = command.Start()
	theirAnswers.Close()
	theirVariables.Close()
	if err != nil {
		ourVariables.Close()
		return err
	}
	// When this fails, the daemon has ended, and what it said or how it ended tells more.
	_, _ = ourVariables.Write(told)
	// The daemon reads until the end.
	ourVariables.Close()
	var said answer
	if err := json.NewDecoder(answers).Decode(&said); err != nil {
		_ = command.Wait()
		return fmt.Errorf("it ended without a reason: %v", command.ProcessState)
	}
	if !said.Serves {
		_ = command.Wait()
		return errors.New(said.Reason)
	}
	return command.Process.Release()
}
