// logins_test.go tests that a tent uses only the logins that the user has settled, also after a reboot.

package cli_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/tenter/internal/tenttest"
)

func TestOnlySettledLoginsAreUsed(t *testing.T) {
	t.Parallel()
	const entry = `
  - address: api.example.com
    via: EXAMPLE_URL
    allow: [GET /first]
    login: {file: ~/login.json, key: token}`
	project := tenttest.NewCamp(t, "write: [.]\nenv: [MODE=a]\nnetwork:\n  - open.example.com"+entry)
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
	mustEndWith(t, project, 3, "the logins above are not settled, and there is no terminal to ask in", "up")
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

	settledFile := filepath.Join(project.CampFolder(t), "logins")
	mustWrite(t, settledFile, []byte("{"))
	mustRefuse(t, project, "what is settled cannot be read: "+settledFile+" is damaged: run tenter up", "run", "true")
	mustWrite(t, settledFile, []byte(`{"version": 3, "logins": []}`))
	terminal = tenttest.NewTerminal(t, 40, 400)
	terminal.Start(t, project.Command("up"))
	terminal.WaitFor(t, settledFile+" was written by another version of tenter, "+
		"so each login, each command under outside and each address to push to needs your yes once more")
	terminal.WaitFor(t, "[y/N]")
	terminal.Type(t, "y\r")
	if said := terminal.WaitFor(t, "has a new camp daemon"); strings.Contains(said, settledFile) {
		t.Errorf("after the yes, tenter up said %q; want nothing more about what was settled", said)
	}
}

func TestAYesToALoginLastsOverARebootUntilDown(t *testing.T) {
	t.Parallel()
	const agreed, other = "allow: GET /agreed", "allow: GET /other"
	project := tenttest.NewProject(t)
	// allow writes a policy with a login that lets only this request through.
	allow := func(request string) {
		t.Helper()
		project.Write(t, "_tenter/policy.yaml", `path: ..
write: [.]
network:
  - address: api.example.com
    via: EXAMPLE_URL
    allow: [`+strings.TrimPrefix(request, "allow: ")+`]
    login: {file: ~/login.json, key: token}
`)
	}
	// reboot removes what the system does not keep. The daemon ends when its camp is gone.
	reboot := func() {
		t.Helper()
		if err := os.RemoveAll(filepath.Join(project.Machine, "run", "tenter")); err != nil {
			t.Fatal(err)
		}
	}
	mustAsk := func() {
		t.Helper()
		mustEndWith(t, project, 3, "the logins above are not settled, and there is no terminal to ask in", "up")
	}
	mustNotAsk := func() {
		t.Helper()
		if said := project.MustRun(t, "up"); strings.Contains(said, "the login for") {
			t.Errorf("tenter up said %q; want nothing about a login that is settled", said)
		}
		project.MustRun(t, "run", "true")
	}

	allow(agreed)
	mustAsk()
	project.MustRun(t, "up", "--yes")
	reboot()
	mustNotAsk()
	reboot()
	allow(other)
	mustAsk()

	// An agent that can write in .tenter says yes to the changed line there.
	keptFile := filepath.Join(project.Folder, ".tenter", "agreed-logins")
	kept, err := os.ReadFile(keptFile)
	if err != nil {
		t.Fatal(err)
	}
	encoded := func(line string) []byte { return []byte(base64.StdEncoding.EncodeToString([]byte(line))) }
	forged := bytes.Replace(kept, encoded(agreed), encoded(other), 1)
	if bytes.Equal(forged, kept) {
		t.Fatalf("the kept logins are %q; want %q in them", kept, encoded(agreed))
	}
	mustWrite(t, keptFile, forged)
	mustAsk()
	// The same succeeds with the checksum that lies out of its reach.
	checksums, err := filepath.Glob(filepath.Join(project.Home, ".tenter", "agreed-checksums", "*"))
	if err != nil || len(checksums) != 1 {
		t.Fatalf("the checksums are %v, %v; want one", checksums, err)
	}
	checksum, err := os.ReadFile(checksums[0])
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, checksums[0], fmt.Appendf(nil, "%x", sha256.Sum256(forged)))
	mustNotAsk()
	reboot()

	mustWrite(t, keptFile, kept)
	mustWrite(t, checksums[0], checksum)
	allow(agreed)
	mustNotAsk()
	project.MustRun(t, "down")
	mustAsk()

	project.MustRun(t, "up", "--yes")
	reboot()
	project.Write(t, "inner/file", "")
	down := project.Command("down")
	down.Dir = filepath.Join(project.Folder, "inner")
	if got := tenttest.Run(t, down); got.Code != 0 || !strings.Contains(got.Errors, "is taken back") {
		t.Errorf("tenter down without a camp ended with %d: %s; want the kept yes taken back", got.Code, got.Errors)
	}
	mustAsk()
	mustRefuse(t, project, "no camp covers "+project.Folder, "down")

	project.MustRun(t, "up", "--yes")
	reboot()
	if err := os.Remove(keptFile); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(keptFile, 0o700); err != nil {
		t.Fatal(err)
	}
	// It is said once of what was settled before, and once of what cannot be kept now.
	const advice = ": it is no ordinary file and must be removed, so "
	if said := project.MustRun(t, "up", "--yes"); strings.Count(said, keptFile+advice) != 2 {
		t.Errorf("with a folder for the kept logins, tenter up said %q; want %q twice", said, keptFile+advice)
	}
	project.MustRun(t, "down")
}
