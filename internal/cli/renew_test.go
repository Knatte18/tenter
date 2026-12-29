// renew_test.go tests the renewing of logins outside real tents, by programs that the test makes.

package cli_test

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/tenter/internal/tenttest"
)

// writeRenewed is the end of a script that renews the login file for many years.
const writeRenewed = `echo '{"token": "renewed", "end": 4102444800}' > "$HOME/login.new" && mv "$HOME/login.new" "$HOME/login.json"`

// writeProgram makes a program at path from the lines of a shell script.
func writeProgram(t *testing.T, path, script string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

// writeLogin writes the login file of the project with a key that ends after left.
func writeLogin(t *testing.T, project *tenttest.Project, left time.Duration) {
	t.Helper()
	file := filepath.Join(project.Home, "login.json")
	content := fmt.Sprintf(`{"token": "old", "end": %d}`, time.Now().Add(left).Unix())
	if err := errors.Join(os.WriteFile(file+".new", []byte(content), 0o600), os.Rename(file+".new", file)); err != nil {
		t.Fatal(err)
	}
}

// waitForText waits until file holds text, and returns all that it holds then.
func waitForText(t *testing.T, file, text string) string {
	t.Helper()
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(20 * time.Millisecond) {
		content, err := os.ReadFile(file)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
		if strings.Contains(string(content), text) {
			return string(content)
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s holds %q; want %q in it", file, content, text)
		}
	}
}

// startRenewing starts the camp of project with a login that the command renew renews.
// write holds more items for the list of what is open for writing, each after a comma.
// The programs of the tests lie in the folder tools beside the project, which is in PATH after the folders in first.
// BASE in the arguments stands for the folder around the project.
func startRenewing(t *testing.T, project *tenttest.Project, renew, write, first string) {
	t.Helper()
	base := filepath.Dir(project.Folder)
	inBase := func(text string) string { return strings.ReplaceAll(text, "BASE", base) }
	project.Variables = []string{"PATH=" + inBase(first) + base + "/tools:/usr/bin:/bin"}
	project.Write(t, "_tenter/files/login", "${false-key}")
	project.Write(t, "_tenter/policy.yaml", `path: ..
write: [.`+inBase(write)+`]
read: [`+strconv.Quote(tenttest.Attacker(t))+`]
env: [MODE=a]
network:
  - address: api.example.com
    via: EXAMPLE_URL
    allow: [POST /]
    login: {file: ~/login.json, key: token, expires: end, renew: `+renew+`}
files: {~/.false: login}`)
	project.MustRun(t, "up", "--yes")
}

// besides returns a project in the folder name beside another, on the same machine and with the same home.
func besides(t *testing.T, project *tenttest.Project, name string) *tenttest.Project {
	t.Helper()
	other := *project
	other.Folder = filepath.Join(filepath.Dir(project.Folder), name)
	if err := os.Mkdir(other.Folder, 0o755); err != nil {
		t.Fatal(err)
	}
	return &other
}

func TestTwoCampsRenewTheirLoginOnce(t *testing.T) {
	t.Parallel()
	project := tenttest.NewProject(t)
	server := httptest.NewTLSServer(http.HandlerFunc(func(to http.ResponseWriter, request *http.Request) {
		fmt.Fprint(to, strings.TrimPrefix(request.Header.Get("Authorization"), "Bearer "))
	}))
	t.Cleanup(server.Close)
	project.Route(t, "api.example.com", "23.1.2.3", server.Listener.Addr().String())
	base := filepath.Dir(project.Folder)
	// The pause gives the other camp the time to begin a renewal of its own.
	writeProgram(t, base+"/tools/renewer", `echo "$*" >> "$HOME/runs"
env > "$HOME/environment"
pwd > "$HOME/folder"
ls -A >> "$HOME/folder"
sleep 1
`+writeRenewed)
	writeLogin(t, project, time.Hour)
	other := besides(t, project, "other")
	const script = `while read -r asked; do "$@" "Bearer $(cat ~/.false)" "$EXAMPLE_URL$asked" sent; done`
	var asks []func(string) string
	for _, one := range []*tenttest.Project{project, other} {
		startRenewing(t, one, "renewer -x", "", "")
		_, ask := startAsker(t, one, script, "post")
		if got := ask("/"); got != "200 \"old\"\n" {
			t.Fatalf("before the end of the key, a request gave %s; want the old key", got)
		}
		asks = append(asks, ask)
	}

	writeLogin(t, project, -time.Hour)
	second := make(chan string, 1)
	go func() {
		defer close(second)
		second <- asks[1]("/")
	}()
	for _, got := range []string{asks[0]("/"), <-second} {
		if got != "200 \"renewed\"\n" {
			t.Errorf("after the end of the key, a request gave %s; want it to wait for the new key", got)
		}
	}
	if runs := waitForText(t, project.Home+"/runs", "\n"); runs != "-x\n" {
		t.Errorf("the login was renewed with %q; want one run", runs)
	}
	content, err := os.ReadFile(project.Home + "/environment")
	if err != nil {
		t.Fatal(err)
	}
	// A shell sets these three itself.
	var got []string
	for line := range strings.Lines(string(content)) {
		if name, _, _ := strings.Cut(line, "="); !slices.Contains([]string{"PWD", "SHLVL", "_"}, name) {
			got = append(got, strings.TrimSpace(line))
		}
	}
	slices.Sort(got)
	if want := []string{"HOME=" + project.Home, "MODE=a", "PATH=" + base + "/tools:/usr/bin:/bin"}; !slices.Equal(got, want) {
		t.Errorf("the login was renewed with the variables %q; want %q", got, want)
	}
	folder, err := os.ReadFile(project.Home + "/folder")
	if err != nil || strings.Count(string(folder), "\n") != 1 || !strings.HasPrefix(string(folder), project.Machine+"/run/tenter/renew-") {
		t.Errorf("the login was renewed in %q, %v; want an empty folder beside the camps", folder, err)
	}
}

func TestRenewLivesOnOverUpAndIsEndedWhenItHangs(t *testing.T) {
	t.Parallel()
	t.Run("lives on", func(t *testing.T) {
		t.Parallel()
		project := tenttest.NewProject(t)
		writeProgram(t, filepath.Dir(project.Folder)+"/tools/renewer", `echo run >> "$HOME/runs"
until [ -e "$HOME/go" ]; do sleep 0.1; done
`+writeRenewed)
		writeLogin(t, project, -time.Hour)
		startRenewing(t, project, "renewer", "", "")
		tenttest.StartReady(t, project.Command(append([]string{"run"}, tenttest.Attack(t, "wait")...)...))
		waitForText(t, project.Home+"/runs", "run")
		project.MustRun(t, "up")
		project.MustRun(t, "down", "--yes")
		if err := os.WriteFile(project.Home+"/go", nil, 0o600); err != nil {
			t.Fatal(err)
		}
		waitForText(t, project.Home+"/login.json", "renewed")
		for _, lock := range project.LoginLocks(t) {
			tenttest.WaitForLock(t, lock)
		}
		if runs := waitForText(t, project.Home+"/runs", "run"); runs != "run\n" {
			t.Errorf("the login was renewed with %q; want the one run from before tenter up and down", runs)
		}
	})
	t.Run("hangs", func(t *testing.T) {
		t.Parallel()
		project := tenttest.NewProject(t)
		project.EndRenewsAfter(t, 2*time.Second)
		// The path of the login file clears the screen, and goes on with what looks like a fault of its own.
		project.Home += "\x1b[2J\n2000-01-01T00:00:00Z false"
		if err := os.Mkdir(project.Home, 0o755); err != nil {
			t.Fatal(err)
		}
		// Neither process ends when it is asked to, and the second has a session of its own.
		writeProgram(t, filepath.Dir(project.Folder)+"/tools/renewer", `trap '' TERM
setsid sh -c 'echo $$ > "$HOME/left"; while :; do sleep 1; done' &
while :; do sleep 1; done`)
		writeLogin(t, project, -time.Hour)
		startRenewing(t, project, "renewer", "", "")
		tenttest.StartReady(t, project.Command(append([]string{"run"}, tenttest.Attack(t, "wait")...)...))
		said := waitForText(t, filepath.Join(project.Folder, ".tenter", "faults"), "did not get a later end")
		if want := `home\x1b[2J` + "\n    2000-01-01T00:00:00Z false/login.json did not get a later end"; !strings.Contains(said, want) {
			t.Errorf("the file of faults holds %q; want %q in it", said, want)
		}
		left, err := strconv.Atoi(strings.TrimSpace(waitForText(t, project.Home+"/left", "\n")))
		if err != nil {
			t.Fatal(err)
		}
		if err := syscall.Kill(left, 0); !errors.Is(err, syscall.ESRCH) {
			t.Errorf("what the renew command left behind gives %v; want it ended", err)
		}
		if folders, err := filepath.Glob(project.Machine + "/run/tenter/renew-*"); err != nil || len(folders) > 0 {
			t.Errorf("the renewal left %v, %v; want nothing", folders, err)
		}
	})
}

func TestRenewSaysWhyItsProcessGaveNoAnswer(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		// script runs in place of the process that renews the login.
		script string
		// want begins the reason why the login file is not renewed.
		want string
	}{
		{"answer with an unknown field", `echo '{"fault":null,"new":1}'`,
			"the process that renews it gave an answer that cannot be read: "},
		{"refusal", `echo 'tenter: error: no such word' >&2; exit 125`, "no such word"},
		{"killed", `echo secret >&2; kill -9 $$`, "the process that renews it ended without a reason: signal: 9"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			project := tenttest.NewProject(t)
			project.PlayRenewal(t, tt.script)
			writeProgram(t, filepath.Dir(project.Folder)+"/tools/renewer", writeRenewed)
			writeLogin(t, project, -time.Hour)
			startRenewing(t, project, "renewer", "", "")
			tenttest.StartReady(t, project.Command(append([]string{"run"}, tenttest.Attack(t, "wait")...)...))
			want := "the login file " + project.Home + "/login.json is not renewed: " + tt.want
			// What a process that was not refused has written can hold a part of a login.
			if said := waitForText(t, filepath.Join(project.Folder, ".tenter", "faults"), want); strings.Contains(said, "secret") {
				t.Errorf("the file of faults holds %q; want nothing that the process wrote", said)
			}
		})
	}
}

func TestRenewFindsNoProgramThatAnAgentCouldHaveWritten(t *testing.T) {
	t.Parallel()
	// refuses is where the program of renew lies when a start is refused, seen from the folder around the project.
	const refuses = "agent/renewer"
	tests := []struct {
		name string
		// write is opened for writing in the camp, and othersWrite in a live tent of another camp.
		write, othersWrite string
		// first holds the folders of PATH before that of the tools.
		first string
		// want is the folder of the program that renew finds by its name.
		want string
	}{
		{"folder that is not open for writing", "", "", "BASE/agent:", "agent"},
		{"folder that the tent can write in", ", BASE/agent", "", "BASE/agent:", "tools"},
		{"folder that a tent in another camp can write in", "", ", BASE/agent", "BASE/agent:", "tools"},
		// The program of renew itself lies beside the link.
		{"link into a folder that the tent can write in", ", BASE/agent", "", "BASE/links:", "tools"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			project := tenttest.NewProject(t)
			base := filepath.Dir(project.Folder)
			for _, folder := range []string{"agent", "tools"} {
				writeProgram(t, filepath.Join(base, folder, "helper"), `echo `+folder+` > "$HOME/helped"`)
			}
			renewer := "tools/renewer"
			if strings.Contains(tt.first, "links") {
				renewer = "links/renewer"
			}
			writeProgram(t, filepath.Join(base, renewer), "helper\n"+writeRenewed)
			if err := os.MkdirAll(base+"/links", 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("../agent/helper", base+"/links/helper"); err != nil {
				t.Fatal(err)
			}
			writeLogin(t, project, time.Hour)
			if tt.othersWrite != "" {
				other := besides(t, project, "other")
				startRenewing(t, other, "renewer", tt.othersWrite, "")
				tenttest.StartReady(t, other.Command(append([]string{"run"}, tenttest.Attack(t, "wait")...)...))
			}
			startRenewing(t, project, "renewer", tt.write, tt.first)
			tenttest.StartReady(t, project.Command(append([]string{"run"}, tenttest.Attack(t, "wait")...)...))
			writeLogin(t, project, -time.Hour)
			waitForText(t, project.Home+"/login.json", "renewed")
			if helped := waitForText(t, project.Home+"/helped", "\n"); helped != tt.want+"\n" {
				t.Errorf("the renew command found the program in %q; want the one in %s", helped, tt.want)
			}

			if tt.want == "agent" {
				return
			}
			writeProgram(t, filepath.Join(base, refuses), writeRenewed)
			project.Variables = []string{"PATH=" + base + "/agent:/usr/bin:/bin"}
			said, code := project.Tenter(t, "run", "true")
			if code != 125 || !strings.Contains(said, "tenter starts "+filepath.Join(base, refuses)+" outside the tents") {
				t.Errorf("tenter run ended with %d and said %q; want the program of renew refused", code, said)
			}
			if named := strings.Contains(said, "in the camp of "+base+"/other/_tenter"); named != (tt.othersWrite != "") {
				t.Errorf("tenter run said %q; it names the other camp: %v", said, named)
			}
		})
	}
}

func TestOnlyASettledLoginOfTheNewestTentIsRenewed(t *testing.T) {
	t.Parallel()
	project := tenttest.NewProject(t)
	writeProgram(t, filepath.Dir(project.Folder)+"/tools/renewer", `echo "$1" >> "$HOME/runs"
[ "$1" = right ] || exit 1
`+writeRenewed)
	faults := filepath.Join(project.Folder, ".tenter", "faults")
	startWaiting := func() *exec.Cmd {
		tent := project.Command(append([]string{"run"}, tenttest.Attack(t, "wait")...)...)
		tenttest.StartReady(t, tent)
		return tent
	}
	writeLogin(t, project, time.Hour)
	startRenewing(t, project, "renewer wrong", "", "")
	old := startWaiting()
	policy, err := os.ReadFile(filepath.Join(project.Folder, "_tenter", "policy.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	project.Write(t, "_tenter/policy.yaml", strings.Replace(string(policy), "renewer wrong", "renewer right", 1))
	hasOld := fmt.Sprintf("which process %d runs", old.Process.Pid)
	if said := project.MustRun(t, "up", "--yes"); !strings.Contains(said, hasOld+", still has the old login") {
		t.Errorf("tenter up said %q; want the tent with the old login named", said)
	}
	writeLogin(t, project, -time.Hour)
	if said := waitForText(t, faults, "no live tent has the settled login"); !strings.Contains(said, hasOld) {
		t.Errorf("the file of faults holds %q; want the tent with the old login named", said)
	}
	if _, err := os.Stat(project.Home + "/runs"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the login of the old tent was renewed: %v", err)
	}

	newest := startWaiting()
	// The next program tries at once, whatever the one before has tried.
	project.MustRun(t, "up")
	waitForText(t, project.Home+"/login.json", "renewed")

	record, _ := recordOf(t, project, newest)
	list := filepath.Join(filepath.Dir(record), "list")
	content, err := os.ReadFile(list)
	if err != nil {
		t.Fatal(err)
	}
	// The record itself has the form that is known, and only the list does not say where the agent can write.
	if err := os.WriteFile(list, []byte("of another version"), 0o600); err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("which process %d runs, in the camp of %s, does not say where its agent can write",
		newest.Process.Pid, filepath.Join(project.Folder, "_tenter"))
	if said := project.MustRun(t, "up"); !strings.Contains(said, want) {
		t.Errorf("tenter up said %q; want %q in it", said, want)
	}
	writeLogin(t, project, -time.Hour)
	waitForText(t, faults, want)
	if runs := waitForText(t, project.Home+"/runs", "\n"); runs != "right\n" {
		t.Errorf("the renew command ran with %q; want only the settled line, and nothing beside a tent of another version", runs)
	}
	if err := os.WriteFile(list, content, 0o600); err != nil {
		t.Fatal(err)
	}
}
