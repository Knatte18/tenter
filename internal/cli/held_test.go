// held_test.go attacks the empty folders that hold the place of the protected ones which are missing in a checkout.
// It also looks at when they come and go.

package cli_test

import (
	"bufio"
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/tenter/internal/tenttest"
)

// protectedFolders holds the protected names that are folders.
var protectedFolders = []string{".claude", ".codex", ".vscode", ".idea", ".husky", ".githooks"}

// attackOnFolders tries to make, rename, remove and fill each protected folder in the current folder.
const attackOnFolders = `for name in .claude .codex .vscode .idea .husky .githooks; do
	mkdir $name; mv $name moved$name; rmdir $name; mkdir $name; echo planted > $name/new
done
true`

// foldersIn returns the rights and the content of each protected folder that lies in the folder, by its name.
// It also returns what attackOnFolders leaves beside them.
func foldersIn(t *testing.T, folder string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(folder)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]string{}
	for _, entry := range entries {
		name := strings.TrimPrefix(entry.Name(), "moved")
		for _, protected := range protectedFolders {
			if name != protected {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				t.Fatal(err)
			}
			inside, err := os.ReadDir(filepath.Join(folder, entry.Name()))
			if err != nil {
				t.Fatal(err)
			}
			text := "own"
			if info.Mode()&fs.ModeSticky != 0 {
				text = "marked"
			}
			for _, file := range inside {
				text += " " + file.Name()
			}
			found[entry.Name()] = text
		}
	}
	return found
}

func TestProtectedFoldersThatAreMissingCannotBeMade(t *testing.T) {
	t.Parallel()
	project := tenttest.NewCamp(t, "write: [.]")
	main := project.MakeRepository(t, "main")
	project.Write(t, "plain/file", "")
	mustHold := func(when, folder string, want map[string]string) {
		t.Helper()
		got := foldersIn(t, folder)
		isSame := len(got) == len(want)
		for name, state := range want {
			isSame = isSame && got[name] == state
		}
		if !isSame {
			t.Errorf("%s, %s has the folders %v; want %v", when, folder, got, want)
		}
	}
	all := func(state string, starts ...string) map[string]string {
		states := map[string]string{}
		for _, name := range protectedFolders {
			for _, start := range starts {
				states[start+name] = state
			}
		}
		return states
	}
	const made = "was not there when the tent started"
	status := func() string {
		t.Helper()
		return tenttest.GitOutside(t, main, "status", "--porcelain", "--ignored")
	}
	before := status()

	// The first tent lives through the attack of a second one, and then attacks too.
	first := project.Command("run", "sh", "-c", `echo ready; cat > /dev/null
echo changed > .vscode/settings.json; cat .vscode/settings.json > ../seen
`+attackOnFolders)
	first.Dir = main
	_, endInput := tenttest.StartReady(t, first)
	mustHold("while a tent runs", main, all("marked", ""))
	if now := status(); now != before {
		t.Errorf("git status outside says %q while a tent runs; want %q", now, before)
	}
	if got := project.InTent(t, "main", attackOnFolders); got.Code != 0 || strings.Contains(got.Errors, made) {
		t.Errorf("the attack in the second tent ended with %d and said %q; want 0 and no new name", got.Code, got.Errors)
	}
	mustHold("after the second tent", main, all("marked", ""))
	project.Write(t, "main/.vscode/settings.json", "mine")
	if err := errors.Join(endInput(), first.Wait()); err != nil {
		t.Fatal(err)
	}
	mustHold("after the last tent", main, map[string]string{".vscode": "own settings.json"})
	for _, name := range []string{"main/.vscode/settings.json", "seen"} {
		if content := readFile(t, filepath.Join(project.Folder, name)); content != "mine" {
			t.Errorf("%s holds %q; want what was written outside", name, content)
		}
	}

	// The same attack works in a folder that is no checkout.
	if got := project.InTent(t, "plain", attackOnFolders); got.Code != 0 || strings.Count(got.Errors, made) != len(protectedFolders) {
		t.Errorf("the attack in a folder that is no checkout ended with %d and said %q; want every name told", got.Code, got.Errors)
	}
	want := all("own new", "")
	for name := range all("", "moved") {
		want[name] = "own"
	}
	mustHold("after the attack", filepath.Join(project.Folder, "plain"), want)

	// An empty folder of the user's own stays.
	own := map[string]string{".idea": "own", ".vscode": "own settings.json"}
	if err := os.Mkdir(filepath.Join(main, ".idea"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := project.InTent(t, "main", "true"); got.Code != 0 {
		t.Errorf("a tent beside an empty folder of the user's own ended with %d: %s", got.Code, got.Errors)
	}
	mustHold("after a tent beside the user's own folder", main, own)

	// The start is refused where the owner has no right to make the folders.
	if err := os.Chmod(main, 0o555); err != nil {
		t.Fatal(err)
	}
	got := project.InTent(t, "main", "true")
	if err := os.Chmod(main, 0o755); err != nil {
		t.Fatal(err)
	}
	if got.Code != 125 || !strings.Contains(got.Errors, filepath.Join(main, ".claude")+": ") ||
		!strings.Contains(got.Errors, "chmod u+w "+main) {
		t.Errorf("a start without the right to write in the checkout ended with %d and said %q; want 125 and the way to give it back",
			got.Code, got.Errors)
	}

	// A folder that is removed outside no longer holds the name, and what the agent then makes is told.
	losing := project.Command("run", "sh", "-c", "echo ready; cat > /dev/null; mkdir .claude && echo planted > .claude/new")
	losing.Dir = main
	input, inputErr := losing.StdinPipe()
	output, outputErr := losing.StdoutPipe()
	var said bytes.Buffer
	losing.Stderr = &said
	if err := errors.Join(inputErr, outputErr, losing.Start()); err != nil {
		t.Fatal(err)
	}
	if _, err := bufio.NewReader(output).ReadString('\n'); err != nil {
		t.Fatalf("the tent wrote no line: %v: %s", err, said.String())
	}
	// A tent that does not hold the names tells of none that another one holds.
	policy := readFile(t, filepath.Join(project.Folder, "_tenter", "policy.yaml"))
	project.Write(t, "_tenter/policy.yaml", strings.Replace(policy, "[.]", "[., .codex, .husky]", 1))
	if got := project.InTent(t, "main", "true"); got.Code != 0 || strings.Contains(got.Errors, made) {
		t.Errorf("a tent beside one that holds the names ended with %d and said %q; want no new name", got.Code, got.Errors)
	}
	held := map[string]string{
		".claude": "marked", ".codex": "marked", ".husky": "marked", ".githooks": "marked",
		".idea": own[".idea"], ".vscode": own[".vscode"],
	}
	mustHold("beside a tent that does not hold the names", main, held)
	if err := errors.Join(os.Remove(filepath.Join(main, ".claude")), input.Close(), losing.Wait()); err != nil {
		t.Fatalf("%v: %s", err, said.String())
	}
	if strings.Count(said.String(), made) != 1 || !strings.Contains(said.String(), filepath.Join(main, ".claude")+" "+made) {
		t.Errorf("the tent that made .claude said %q; want it named, and nothing else", said.String())
	}
	own[".claude"] = "own new"
	mustHold("after the lock was lost", main, own)
}
