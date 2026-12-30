// commands.go holds the list of what an agent can ask for, and judges and carries out one request.

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"syscall"
	"time"

	"github.com/Knatte18/tenter/examples/door"
)

// maxMessage is the most bytes that are read of a message.
const maxMessage = 64 << 10

// caller is the agent that a socket belongs to.
type caller struct {
	name string
	// files is the folder that the agent can ask about. No path or link leads out of it.
	files *os.Root
}

// command is something that an agent can ask for.
type command struct {
	// arguments is how many it takes, no more and no fewer.
	arguments int
	run       func(ctx context.Context, from caller, arguments []string) door.Answer
}

// commands holds all that an agent can ask for. What does not stand here is refused.
var commands = map[string]command{
	"whoami": {0, tellName},
	"lines":  {1, countLines},
}

// answer reads one request from the connection, answers it and closes the connection.
func answer(connection net.Conn, from caller, patience time.Duration) {
	defer connection.Close()
	// An error here or below means that the agent has gone, and nobody is left to tell.
	_ = connection.SetDeadline(time.Now().Add(patience))
	var request door.Request
	var result door.Answer
	if err := json.NewDecoder(io.LimitReader(connection, maxMessage)).Decode(&request); err != nil {
		result = refuse("the message is too long, too late or not in the right form")
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), patience)
		result = carryOut(ctx, from, request)
		cancel()
	}
	_ = connection.SetDeadline(time.Now().Add(patience))
	_ = json.NewEncoder(connection).Encode(result)
}

// carryOut runs the command asked for when it stands on the list.
func carryOut(ctx context.Context, from caller, request door.Request) door.Answer {
	listed, isListed := commands[request.Command]
	if !isListed {
		return refuse("there is no such command")
	}
	if len(request.Arguments) != listed.arguments {
		return refuse(fmt.Sprintf("the command takes %d arguments", listed.arguments))
	}
	return listed.run(ctx, from, request.Arguments)
}

// refuse returns the answer to a request that is not carried out.
func refuse(reason string) door.Answer {
	return door.Answer{Errors: "refused: " + reason + "\n", Code: door.Refused}
}

// fail returns the answer of a command that could not do its work.
func fail(err error) door.Answer {
	return door.Answer{Errors: err.Error() + "\n", Code: 1}
}

// tellName answers with the name of the agent that asks.
func tellName(_ context.Context, from caller, _ []string) door.Answer {
	return door.Answer{Output: from.name + "\n"}
}

// countLines answers with the number of lines in the file that the argument names, seen from the agent's folder.
func countLines(ctx context.Context, from caller, arguments []string) door.Answer {
	// Without O_NONBLOCK, a pipe that the agent made would hold the server until someone writes in it.
	file, err := from.files.OpenFile(arguments[0], os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return fail(err)
	}
	defer file.Close()
	if info, err := file.Stat(); err != nil {
		return fail(err)
	} else if !info.Mode().IsRegular() {
		return fail(errors.New("this is not an ordinary file"))
	}
	// The program gets the file that was checked, already open.
	// Its path could lead elsewhere by now, and could look like an option.
	count := exec.CommandContext(ctx, "/usr/bin/wc", "-l")
	count.Env = []string{}
	count.Stdin = file
	// A program can start others, which would otherwise outlive the limit and hold one of the agent's workers.
	// In a group of its own they all end together, and a Ctrl-C in the server's terminal does not reach them.
	count.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	count.Cancel = func() error { return syscall.Kill(-count.Process.Pid, syscall.SIGKILL) }
	count.WaitDelay = time.Second
	output, err := count.Output()
	// The group is ended here too: Cancel does not run when the program has ended and left others behind.
	if count.Process != nil {
		// An error means that nothing of the group is left.
		_ = syscall.Kill(-count.Process.Pid, syscall.SIGKILL)
	}
	if ctx.Err() != nil {
		return fail(errors.New("the command took too long"))
	}
	if err != nil {
		return fail(err)
	}
	return door.Answer{Output: string(output)}
}
