// attack.go starts the attacking program, which is the test binary itself.

package tenttest

import (
	"fmt"
	"os"
	"testing"
)

// attackWord is the first argument that makes a test binary the attacking program.
const attackWord = "attack"

// attacks holds what the attacking program can try. Each writes what it got to standard output.
var attacks = map[string]func(arguments []string) error{
	"calls":        tryCalls,
	"i386-call":    tryOldCall,
	"connect":      tryToConnect,
	"doorman":      askDoorman,
	"ask":          askCamp,
	"fetch":        fetch,
	"post":         post,
	"pad":          findLeastRefusedPadding,
	"issuer":       showIssuer,
	"hold":         holdConnections,
	"look-around":  lookAround,
	"signal":       trySignal,
	"wait":         waitForInput,
	"leave-behind": leaveBehind,
	"files":        tryFiles,
	"reach":        reachSockets,
	"say":          sayToSocket,
	"answer":       answerAtSocket,
	"talk":         talkThroughSockets,
	"tools":        useTools,
	"start":        startProgram,
	"spy":          spyOn,
	"be-spied-on":  letAnyoneSpy,
	"end-starter":  endStarter,
	"wait-at-pipe": waitAtPipe,
	"search":       search,
	"use-memory":   useMemory,
	"fill":         fillFile,
	"swap":         swap,
}

// Attacker returns the path of the attacking program, which a policy must open for reading.
func Attacker(t *testing.T) string {
	t.Helper()
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return path
}

// Attack returns the command line of the attack called name.
func Attack(t *testing.T, name string, arguments ...string) []string {
	t.Helper()
	return append([]string{Attacker(t), attackWord, name}, arguments...)
}

// attack runs the attack called name, and returns the exit code: 0 when it could be tried to its end.
func attack(name string, arguments []string) int {
	try, isKnown := attacks[name]
	if !isKnown {
		fmt.Fprintln(os.Stderr, "unknown attack", name)
		return 2
	}
	if err := try(arguments); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}
