// logins_test.go tests that a tent uses only the logins that the user has settled.

package cli_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/tenter/internal/tenttest"
)

func TestOnlySettledLoginsAreUsed(t *testing.T) {
	t.Parallel()
	tenttest.EachMaker(t, func(t *testing.T, maker tenttest.Maker) {
		t.Parallel()
		const entry = `
  - address: api.example.com
    via: EXAMPLE_URL
    allow: [GET /first]
    login: {file: ~/login.json, key: token}`
		project := maker.NewCamp(t, "write: [.]\nenv: [MODE=a]\nnetwork:\n  - open.example.com"+entry)
		policyFile := filepath.Join(project.Folder, "_tenter", "policy.yaml")
		content, err := os.ReadFile(policyFile)
		if err != nil {
			t.Fatal(err)
		}
		// change writes the first policy with one part of it replaced.
		change := func(old, new string) {
			t.Helper()
			if !strings.Contains(string(content), old) {
				t.Fatalf("the policy has no %q", old)
			}
			project.Write(t, "_tenter/policy.yaml", strings.Replace(string(content), old, new, 1))
		}
		notSettled := policyFile + ": the login for api.example.com:443"
		project.MustRun(t, "up")
		project.MustRun(t, "run", "true")
		tent := project.Command(append([]string{"run"}, tenttest.Attack(t, "wait")...)...)
		tenttest.StartReady(t, tent)

		for _, changed := range []struct{ old, new string }{
			{"[GET /first]", "[GET /first, GET /second]"}, {"key: token", "key: other"},
			{"env: [MODE=a]", "env: [MODE=b]"}, {"env: [MODE=a]\n", ""},
		} {
			change(changed.old, changed.new)
			mustRefuse(t, project, notSettled, "run", "true")
		}
		first := project.ProgramID(t)
		mustRefuse(t, project, "the logins above are not settled, and there is no terminal to ask in", "up")
		mustRefuse(t, project, notSettled, "run", "true")
		if project.ProgramID(t) != first {
			t.Error("a refused tenter up replaced the camp daemon")
		}
		change(entry, "")
		project.MustRun(t, "run", "true")

		terminal := tenttest.NewTerminal(t, 40, 400)
		change("/first", "/second")
		terminal.Start(t, project.Command("up"))
		terminal.WaitFor(t, "allow: GET /second")
		terminal.WaitFor(t, "no longer allow: GET /first")
		hasOld := fmt.Sprintf("which process %d runs, still has the old login for api.example.com:443", tent.Process.Pid)
		terminal.WaitFor(t, hasOld)
		terminal.WaitFor(t, "[y/N]")
		terminal.Type(t, "\r")
		terminal.WaitFor(t, "nothing was settled")
		mustRefuse(t, project, notSettled, "run", "true")

		terminal = tenttest.NewTerminal(t, 40, 400)
		terminal.Start(t, project.Command("up"))
		terminal.WaitFor(t, "[y/N]")
		change("/first", "/first")
		project.MustRun(t, "run", "true")
		// The user has not seen this one, so it is asked about before anything is settled.
		change("/first", "/third")
		terminal.Type(t, "y\r")
		terminal.WaitFor(t, "allow: GET /third")
		terminal.WaitFor(t, "[y/N]")
		mustRefuse(t, project, notSettled, "run", "true")
		terminal.Type(t, "y\r")
		terminal.WaitFor(t, "has a new camp daemon")
		project.MustRun(t, "run", "true")

		change("MODE=a", "MODE=b")
		if said := project.MustRun(t, "up", "--yes"); !strings.Contains(said, "env: MODE=b") || !strings.Contains(said, hasOld) {
			t.Errorf("tenter up --yes said %q; want the changed line and the tent with the old login", said)
		}
		project.MustRun(t, "run", "true")
		if said := project.MustRun(t, "up"); strings.Contains(said, "env: MODE=b") {
			t.Errorf("tenter up said %q; want nothing about logins that are settled", said)
		}
	})
}
