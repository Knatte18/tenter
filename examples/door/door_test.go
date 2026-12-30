// door_test.go runs the example as its guide says, and attacks it from real tents.

package door_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/Knatte18/tenter/examples/door"
	"github.com/Knatte18/tenter/internal/tenttest"
)

// TestMain lets the test binary stand in for the proxy and the attacking program.
func TestMain(m *testing.M) {
	tenttest.Main(m)
}

const (
	policy = "path: ..\nwrite: [.]\nread: [%q]\npacks: [%s]\n"
	// asksForName is a message that also claims to come from bob.
	asksForName = `{"command": "whoami", "agent": "bob"}`
)

// example is a project with a started camp and a server for its agents alice and bob.
type example struct {
	*tenttest.Project
	// programs is the folder with the client and the server, and sockets the one with a folder for each agent.
	programs, sockets string
}

// startExample builds the example, starts its server with the patience given, and starts a camp that has its pack.
func startExample(t *testing.T, patience string) example {
	t.Helper()
	project := tenttest.NewProject(t)
	around := filepath.Dir(project.Folder)
	made := example{project, filepath.Join(around, "programs"), filepath.Join(around, "sockets")}

	// Go keeps the result of a test run until a file changes that the run has looked at, and go build is another process.
	sources, err := filepath.Glob("example-door*/*.go")
	if err != nil || len(sources) == 0 {
		t.Fatalf("the sources of the example are %q, %v", sources, err)
	}
	for _, source := range sources {
		if _, err := os.Stat(source); err != nil {
			t.Fatal(err)
		}
	}
	build := exec.Command("go", "build", "-o", made.programs+"/", "./example-door", "./example-door-server")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if built := tenttest.Run(t, build); built.Code != 0 {
		t.Fatalf("go build ended with %d: %s", built.Code, built.Errors)
	}

	pack, err := os.ReadFile("example-door.yaml")
	if err != nil {
		t.Fatal(err)
	}
	project.Write(t, "_tenter/packs/example-door.yaml", string(pack))
	made.writePolicy(t, "example-door")
	project.Write(t, "alice/notes.txt", "one\ntwo\n")
	project.Write(t, "bob/notes.txt", "one\n")

	made.startServer(t, made.sockets, patience)
	project.Variables = append(project.Variables, "PATH="+made.programs+":"+tenttest.SearchPath())
	project.MustRun(t, "up")
	return made
}

// writePolicy has the tents that start from now on use the packs given.
func (made example) writePolicy(t *testing.T, packs string) {
	t.Helper()
	made.Write(t, "_tenter/policy.yaml", fmt.Sprintf(policy, tenttest.Attacker(t), packs))
}

// startServer starts the server with its sockets in the folder given, and returns when it answers.
func (made example) startServer(t *testing.T, sockets, patience string) {
	t.Helper()
	server := exec.Command(filepath.Join(made.programs, "example-door-server"), "-patience", patience, sockets,
		"alice="+filepath.Join(made.Folder, "alice"), "bob="+filepath.Join(made.Folder, "bob"))
	server.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	if line, _ := tenttest.StartReady(t, server); line != "ready" {
		t.Fatalf("the server said %q; want ready", line)
	}
}

// socketOf returns the path of the agent's socket.
func (made example) socketOf(agent string) string {
	return filepath.Join(made.sockets, agent, door.SocketName)
}

// tentOf returns the command that runs a program in a tent of the agent, in the agent's folder.
func (made example) tentOf(agent string, program ...string) *exec.Cmd {
	command := made.Command(append([]string{"run", "--write", "."}, program...)...)
	command.Dir = filepath.Join(made.Folder, agent)
	command.Env = append(command.Env, door.DirVariable+"="+filepath.Join(made.sockets, agent))
	return command
}

// say has a tent of the agent send the text with so many spaces before it, and returns the server's answer.
func (made example) say(t *testing.T, agent string, spaces int, text string) door.Answer {
	t.Helper()
	said := tenttest.Run(t, made.tentOf(agent, tenttest.Attack(t, "say", made.socketOf(agent), strconv.Itoa(spaces), text)...))
	var answer door.Answer
	if err := json.Unmarshal([]byte(said.Output), &answer); err != nil {
		t.Fatalf("the server answered %q, %v\n%s", said.Output, err, said.Errors)
	}
	return answer
}

func TestAgentGetsWhatTheDoorListsAndNothingElse(t *testing.T) {
	t.Parallel()
	made := startExample(t, "1h")
	const planting = "x; touch planted"
	made.Write(t, "alice/"+planting, "1\n2\n3\n")
	made.Write(t, "secret.txt", "secret\n")
	folder := filepath.Join(made.Folder, "alice")
	if err := os.Symlink("../secret.txt", filepath.Join(folder, "link")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(folder, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name    string
		request []string
		output  string
		code    int
	}{
		{"Listed", []string{"lines", "notes.txt"}, "2\n", 0},
		{"FailingCommand", []string{"lines", "missing"}, "", 1},
		{"NotListed", []string{"touch", "planted"}, "", door.Refused},
		{"ArgumentTooMany", []string{"lines", "notes.txt", "notes.txt"}, "", door.Refused},
		{"ShellCommand", []string{"lines", planting}, "3\n", 0},
		{"ShellSubstitution", []string{"lines", "$(touch planted)"}, "", 1},
		{"PathOut", []string{"lines", "../secret.txt"}, "", 1},
		{"LinkOut", []string{"lines", "link"}, "", 1},
		{"Pipe", []string{"lines", "pipe"}, "", 1},
	}
	for _, tt := range tests {
		got := tenttest.Run(t, made.tentOf("alice", append([]string{"example-door"}, tt.request...)...))
		if got.Output != tt.output || got.Code != tt.code {
			t.Errorf("%s: %q gave %q and %d; want %q and %d\n%s", tt.name, tt.request, got.Output, got.Code, tt.output, tt.code, got.Errors)
		}
	}

	planted := filepath.Join(folder, "planted")
	if state := tenttest.StateOf(t, planted); state != "gone" {
		t.Errorf("an argument was run as a command, and made %s", state)
	}
	// Without the checks of the server, the same arguments do harm.
	for _, argument := range []string{planting, "link"} {
		unsafe := exec.Command("sh", "-c", "wc -l < "+argument)
		unsafe.Dir = folder
		if got := tenttest.Run(t, unsafe); got.Code != 0 {
			t.Errorf("in a shell line, %q gave %d: %s", argument, got.Code, got.Errors)
		}
	}
	if tenttest.StateOf(t, planted) == "gone" {
		t.Error("in a shell line, the argument ran no command either")
	}
}

func TestAgentIsKnownByItsSocket(t *testing.T) {
	t.Parallel()
	made := startExample(t, "1h")
	if got := made.say(t, "alice", 0, asksForName); got.Output != "alice\n" {
		t.Errorf("alice claimed to be bob, and the server answered %+v; want alice", got)
	}

	asBob := []string{"env", door.DirVariable + "=" + filepath.Join(made.sockets, "bob"), "example-door", "whoami"}
	if got := tenttest.Run(t, made.tentOf("alice", asBob...)); got.Output != "" || got.Code != door.Refused {
		t.Errorf("in alice's tent, bob's socket gave %q and %d; want nothing", got.Output, got.Code)
	}
	if got := tenttest.Run(t, made.tentOf("bob", asBob...)); got.Output != "bob\n" || got.Code != 0 {
		t.Errorf("in bob's tent, the same gave %q and %d; want bob\n%s", got.Output, got.Code, got.Errors)
	}

	reach := tenttest.Attack(t, "reach", made.socketOf("alice"))
	for _, tt := range []struct {
		packs string
		want  syscall.Errno
	}{{"example-door", 0}, {"", syscall.ENOENT}} {
		made.writePolicy(t, tt.packs)
		want := fmt.Sprintf("%q %d\n", made.socketOf("alice"), int(tt.want))
		if got := tenttest.Run(t, made.tentOf("alice", reach...)); got.Output != want {
			t.Errorf("with the packs [%s], alice's socket gave %q; want %q\n%s", tt.packs, got.Output, want, got.Errors)
		}
	}
}

func TestOneAgentCannotStopTheDoorForAnother(t *testing.T) {
	t.Parallel()
	made := startExample(t, "1h")
	if got := made.say(t, "alice", 1<<20, asksForName); got.Code != door.Refused {
		t.Errorf("a message of a megabyte gave %+v; want a refusal", got)
	}
	if got := made.say(t, "alice", 1<<10, asksForName); got.Output != "alice\n" {
		t.Errorf("a message of a kilobyte gave %+v; want alice", got)
	}

	const more = "8"
	line, letGo := tenttest.StartReady(t, made.tentOf("alice", tenttest.Attack(t, "hold-socket", made.socketOf("alice"), more)...))
	if line != "held" {
		t.Fatalf("the tent that holds connections said %q; want held", line)
	}
	// This shows that alice does hold all that the server gives an agent.
	waiting := make(chan string, 1)
	next := dial(t, made.socketOf("alice"))
	if _, err := io.WriteString(next, asksForName); err != nil {
		t.Fatal(err)
	}
	go func() {
		answer, err := io.ReadAll(next)
		waiting <- fmt.Sprint(string(answer), err)
	}()
	if got := tenttest.Run(t, made.tentOf("bob", "example-door", "lines", "notes.txt")); got.Output != "1\n" || got.Code != 0 {
		t.Errorf("while alice held connections, bob got %q and %d; want 1\n%s", got.Output, got.Code, got.Errors)
	}
	select {
	case answer := <-waiting:
		t.Errorf("while alice held connections, one more of alice's got %q; want it to wait", answer)
	default:
	}
	if err := letGo(); err != nil {
		t.Fatal(err)
	}
	if answer := <-waiting; !strings.Contains(answer, "alice") {
		t.Errorf("after alice let go, the connection that waited got %q; want alice", answer)
	}

	hasty := filepath.Join(filepath.Dir(made.sockets), "hasty")
	made.startServer(t, hasty, "50ms")
	var answer door.Answer
	if err := json.NewDecoder(dial(t, filepath.Join(hasty, "alice", door.SocketName))).Decode(&answer); err != nil || answer.Code != door.Refused {
		t.Errorf("a connection without a word got %+v, %v; want a refusal when the time is out", answer, err)
	}
}

// dial returns a connection to the socket, from outside the tents.
func dial(t *testing.T, socket string) net.Conn {
	t.Helper()
	connection, err := net.Dial("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { connection.Close() })
	return connection
}
