// push_test.go tests git push through the git door, to a server on this machine that takes a false login.

package doortest_test

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Knatte18/tenter/internal/tenttest"
)

// falseLogin is the password that the server takes. No answer to an agent may hold it.
const falseLogin = "false-login-7f3a"

// pushCommands lets a tent in on a push to any branch but a main one.
const pushCommands = "write: [.]\npacks: [git]\ngit: [add, commit, switch, push]"

// farEnd is a server on this machine with repositories that git can push to.
type farEnd struct {
	*httptest.Server
	// folder holds the repositories.
	folder string
	// reached counts the requests, with and without a login.
	reached atomic.Int32
	// onPack is called before the server takes the commits of a push, and may be nil.
	onPack atomic.Pointer[func(*http.Request)]
}

// newFarEnd starts a server without any repository, which is gone when the test ends.
func newFarEnd(t *testing.T) *farEnd {
	t.Helper()
	programs := strings.TrimSpace(tenttest.GitOutside(t, t.TempDir(), "--exec-path"))
	far := &farEnd{folder: t.TempDir()}
	backend := &cgi.Handler{
		Path: filepath.Join(programs, "git-http-backend"),
		Env: []string{
			"GIT_PROJECT_ROOT=" + far.folder, "GIT_HTTP_EXPORT_ALL=1", "REMOTE_USER=you",
			"GIT_CONFIG_NOSYSTEM=1", "HOME=" + t.TempDir(),
		},
		// It complains of each repository that the server does not have.
		Stderr: io.Discard,
	}
	far.Server = httptest.NewServer(http.HandlerFunc(func(answer http.ResponseWriter, request *http.Request) {
		far.reached.Add(1)
		if _, password, _ := request.BasicAuth(); password != falseLogin {
			answer.Header().Set("WWW-Authenticate", `Basic realm="far"`)
			http.Error(answer, "who are you", http.StatusUnauthorized)
			return
		}
		if onPack := far.onPack.Load(); onPack != nil && request.Method == http.MethodPost &&
			strings.HasSuffix(request.URL.Path, "/git-receive-pack") {
			(*onPack)(request)
			// The backend of git never ends when it is given less than the request says it holds.
			if request.Context().Err() != nil {
				return
			}
		}
		backend.ServeHTTP(answer, request)
	}))
	t.Cleanup(far.Close)
	return far
}

// add makes a repository with the name from the one in the folder, which then has its address. It returns its path.
func (far *farEnd) add(t *testing.T, name, folder string) string {
	t.Helper()
	path := filepath.Join(far.folder, name)
	tenttest.Git(t, far.folder, "clone", "--quiet", "--bare", folder, path)
	tenttest.Git(t, folder, "config", "remote.origin.url", far.URL+"/"+name)
	return path
}

// logIn lets the user of the project in at the server, by a login that git finds in their home folder.
func (far *farEnd) logIn(t *testing.T, project *tenttest.Project, password string) {
	t.Helper()
	project.WriteHome(t, ".gitconfig", yourName+"[credential]\n\thelper = store\n")
	project.WriteHome(t, ".git-credentials", strings.Replace(far.URL, "://", "://you:"+password+"@", 1)+"\n")
}

// branchesOf returns each branch and tag of the repository, with what it leads to.
func branchesOf(t *testing.T, repository string) string {
	t.Helper()
	return tenttest.GitOutside(t, repository, "for-each-ref", "--format=%(refname) %(objectname)")
}

// idOf returns the name of the commit that the words stand for in the repository.
func idOf(t *testing.T, repository, words string) string {
	t.Helper()
	return strings.TrimSpace(tenttest.GitOutside(t, repository, "rev-parse", words))
}

// mustHideLogin fails the test when an answer to the agent holds the login.
func mustHideLogin(t *testing.T, got tenttest.Finished) {
	t.Helper()
	if strings.Contains(got.Output+got.Errors, falseLogin) {
		t.Errorf("the tent was told the login: %q and %q", got.Output, got.Errors)
	}
}

func TestPushSendsOnlyTheCheckedOutBranchToItsOwnName(t *testing.T) {
	t.Parallel()
	project := tenttest.NewCamp(t, pushCommands)
	far := newFarEnd(t)
	far.logIn(t, project, falseLogin)
	main := project.MakeRepository(t, "main")
	commitFiles(t, main, "second", "a", "dir/b")
	commitFiles(t, main, "third", "a")
	// The branch there leaves the main one before its end, so no branch there ends where the two part.
	tenttest.Git(t, main, "branch", "early", "main~1")
	farMain := far.add(t, "main.git", main)
	tenttest.Git(t, main, "tag", "v1")
	tree := filepath.Join(project.Folder, "tree")
	tenttest.Git(t, main, "worktree", "add", "--quiet", "-b", "of-tree", tree)
	// The main branch of this one has another name, and the one of the third is not told.
	trunk := project.MakeRepository(t, "trunk")
	tenttest.Git(t, trunk, "checkout", "--quiet", "-b", "trunk")
	farTrunk := far.add(t, "trunk.git", trunk)
	untold := project.MakeRepository(t, "untold")
	tenttest.Git(t, untold, "checkout", "--quiet", "-b", "topic")
	farUntold := far.add(t, "untold.git", untold)
	tenttest.Git(t, farUntold, "symbolic-ref", "HEAD", "refs/heads/gone")
	commitFiles(t, untold, "more", "a")
	// A push of this one goes to another repository than the address it has, whose main branch is the one to push.
	mirrored := project.MakeRepository(t, "mirrored")
	far.add(t, "mirror.git", mirrored)
	tenttest.Git(t, mirrored, "checkout", "--quiet", "-b", "topic")
	farReal := far.add(t, "real.git", mirrored)
	tenttest.Git(t, mirrored, "config", "remote.origin.url", far.URL+"/mirror.git")
	commitFiles(t, mirrored, "more", "a")
	project.WriteHome(t, ".gitconfig", yourName+"[credential]\n\thelper = store\n"+
		"[url \""+far.URL+"/real.git\"]\n\tpushInsteadOf = "+far.URL+"/mirror.git\n")
	project.MustRun(t, "up", "--yes")
	settings := settingsOf(t, main)

	const commit = "echo x >> new && git add new && git commit -qm more && "
	sent := []struct{ folder, script, branch, said string }{
		{"main", "git switch -qc topic && " + commit + "git push", "topic", "topic is pushed to origin"},
		{"main", "git push origin topic", "topic", "already"},
		{"main", commit + "git push -u origin topic", "topic", "the tracked branch was not set"},
		{"main", "git switch -q early && " + commit + commit + "git push", "early", "early is pushed"},
		{"tree", commit + "git push", "of-tree", "of-tree is pushed"},
		{"main", "git switch -qc same main && git push", "same", "same is pushed"},
	}
	shell := project.OpenShell(t)
	for _, tt := range sent {
		before := branchesOf(t, farMain)
		got := shell.Run(t, tt.folder, tt.script)
		mustHideLogin(t, got)
		if got.Code != 0 || !strings.Contains(got.Errors, tt.said) {
			t.Errorf("%s: it ended with %d and said %q; want %q", tt.script, got.Code, got.Errors, tt.said)
			continue
		}
		if there, here := idOf(t, farMain, tt.branch), idOf(t, main, tt.branch); there != here {
			t.Errorf("%s: the branch there is at %s; want %s", tt.script, there, here)
		}
		for line := range strings.Lines(before) {
			if name, _, _ := strings.Cut(line, " "); name != "refs/heads/"+tt.branch && !strings.Contains(branchesOf(t, farMain), line) {
				t.Errorf("%s: %s was changed too", tt.script, name)
			}
		}
	}
	if seen := branchesOf(t, farMain); strings.Contains(seen, "refs/tags/") {
		t.Errorf("a push sent a tag: %s", seen)
	}
	// Every commit must have arrived whole, and the repository there must not think that it has only a part.
	tenttest.Git(t, farMain, "fsck", "--full", "--strict")
	if _, err := os.Stat(filepath.Join(farMain, "shallow")); err == nil {
		t.Error("after a push, the repository there has only a part of its history")
	}
	if got := settingsOf(t, main); got != settings {
		t.Errorf("a push changed the settings of the repository to\n%s\nfrom\n%s", got, settings)
	}

	// Somebody else has pushed to this one.
	tenttest.Git(t, farMain, "update-ref", "refs/heads/same", idOf(t, farMain, "topic"))
	refused := []struct{ folder, script, said string }{
		{"main", "git switch -q main && git push", "main counts as a main branch"},
		{"main", "git switch -q topic && git push origin main", "not the branch that is checked out"},
		{"main", "git push origin topic:main", "not the branch that is checked out"},
		{"main", "git push origin +topic", "not the branch that is checked out"},
		{"main", "git push origin v1", "not the branch that is checked out"},
		{"main", "git push --force", "never pushes with force"},
		{"main", "git push origin --delete topic", "outside the tent"},
		{"main", "git push " + far.URL + "/trunk.git topic", "takes only git push"},
		{"main", "git switch -q --detach && git push", "no branch is checked out"},
		{"main", "git switch -q same && " + commit + "git push", "never pushes with force"},
		{"trunk", "git push", "trunk is the main branch of origin"},
		{"untold", "git push", "does not say which its main branch is"},
		{"mirrored", "git push", "topic is the main branch of origin"},
	}
	all := func() string {
		return branchesOf(t, farMain) + branchesOf(t, farTrunk) + branchesOf(t, farUntold) + branchesOf(t, farReal)
	}
	before := all()
	for _, tt := range refused {
		got := shell.Run(t, tt.folder, tt.script)
		mustHideLogin(t, got)
		if got.Code == 0 || !strings.Contains(got.Errors, tt.said) {
			t.Errorf("%s: it ended with %d and said %q; want %q", tt.script, got.Code, got.Errors, tt.said)
		}
	}
	mustHideLogin(t, shell.End(t))
	if after := all(); after != before {
		t.Errorf("after the refusals, the branches there are\n%s; want\n%s", after, before)
	}

	// Alone, the word for main branches gives nothing. Beside push it opens every one of them.
	policy := filepath.Join(project.Folder, "_tenter", "policy.yaml")
	written, err := os.ReadFile(policy)
	if err != nil {
		t.Fatal(err)
	}
	with := func(words string) {
		t.Helper()
		content := strings.Replace(string(written), "git: [add, commit, switch, push]", "git: ["+words+"]", 1)
		if err := os.WriteFile(policy, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		project.MustRun(t, "up", "--yes")
	}
	with("push-main")
	if got := project.InTent(t, "untold", "git push"); got.Code == 0 || branchesOf(t, farUntold) == "" || all() != before {
		t.Errorf("with push-main alone, git push ended with %d and said %q", got.Code, got.Errors)
	}
	with("add, commit, switch, push, push-main")
	for _, folder := range []string{"main", "trunk", "untold"} {
		script := "git push"
		if folder == "main" {
			script = "git switch -q main && " + commit + script
		}
		if got := project.InTent(t, folder, script); got.Code != 0 {
			t.Errorf("with push-main, git push in %s ended with %d and said %q", folder, got.Code, got.Errors)
		}
	}
	if there, here := idOf(t, farMain, "main"), idOf(t, main, "main"); there != here {
		t.Errorf("with push-main, the main branch there is at %s; want %s", there, here)
	}
}

func TestPushGoesOnlyWhereTheUserSaidYes(t *testing.T) {
	t.Parallel()
	project := tenttest.NewCamp(t, pushCommands)
	far, other := newFarEnd(t), newFarEnd(t)
	far.logIn(t, project, falseLogin)
	main := project.MakeRepository(t, "main")
	farMain := far.add(t, "main.git", main)
	tenttest.Git(t, main, "checkout", "--quiet", "-b", "topic")
	commitFiles(t, main, "more", "a")
	address := far.URL + "/main.git"

	const unsettled = "someone outside must run tenter up"
	mustBeRefused := func(when, folder, want string) {
		t.Helper()
		before := far.reached.Load() + other.reached.Load()
		got := project.InTent(t, folder, "git push")
		if got.Code == 0 || !strings.Contains(got.Errors, want) || far.reached.Load()+other.reached.Load() != before {
			t.Errorf("%s, git push ended with %d and said %q; want %q, and nothing sent", when, got.Code, got.Errors, want)
		}
		if strings.Contains(got.Errors, other.URL) {
			t.Errorf("%s, the tent was told the address: %q", when, got.Errors)
		}
	}
	mustAsk := func(wanted ...string) {
		t.Helper()
		said, code := project.Tenter(t, "up")
		for _, want := range append(wanted, filepath.Join(main, ".git"), "addresses above are not settled") {
			if code != 3 || !strings.Contains(said, want) {
				t.Errorf("tenter up ended with %d and said\n%s; want %q", code, said, want)
			}
		}
	}
	mustBeRefused("before any yes", "main", unsettled)
	mustAsk("new:", "address: "+address)
	mustBeRefused("without a yes", "main", unsettled)
	project.MustRun(t, "up", "--yes")
	if got := project.InTent(t, "main", "git push"); got.Code != 0 || idOf(t, farMain, "topic") != idOf(t, main, "topic") {
		t.Errorf("after the yes, git push ended with %d and said %q", got.Code, got.Errors)
	}
	project.MustRun(t, "up")

	// An address for a push alone counts before the other.
	for _, name := range []string{"url", "pushurl"} {
		tenttest.Git(t, main, "config", "remote.origin."+name, other.URL+"/main.git")
		mustBeRefused("with another "+name, "main", unsettled)
		mustAsk("changed:", "address: "+other.URL+"/main.git", "no longer address: "+address)
		tenttest.Git(t, main, "config", "remote.origin.url", address)
	}
	tenttest.Git(t, main, "config", "--unset", "remote.origin.pushurl")
	project.MustRun(t, "up")

	// A tent locks what an agent made in an earlier one, and nobody has said yes to that.
	made := project.InTent(t, ".", "git init -qb topic made && cd made && git config user.name a && git config user.email a@b && "+
		"git commit -q --allow-empty -m x && git remote add origin "+other.URL+"/made.git")
	if made.Code != 0 {
		t.Fatalf("the agent could make no repository: %s", made.Errors)
	}
	mustBeRefused("in a repository of an agent", "made", unsettled)

	// A host in brackets can hold two colons in a row, which also stand after the name of a helper.
	tenttest.Git(t, main, "config", "remote.origin.url", "you@[fd00::2]:main.git")
	mustAsk("changed:", "address: you@[fd00::2]:main.git")

	// These would start a program of the repository at the other end, or show the login.
	for _, tt := range []struct{ address, want string }{
		{farMain, "only to an address with https, http or ssh"},
		{"file://" + farMain, "only to an address with https, http or ssh"},
		{"ext::sh -c x", "only to an address with https, http or ssh"},
		{"ext::sh -c [x", "only to an address with https, http or ssh"},
		{strings.Replace(address, "://", "://you:"+falseLogin+"@", 1), "holds a password"},
	} {
		tenttest.Git(t, main, "config", "remote.origin.url", tt.address)
		mustBeRefused("with the address "+tt.address, "main", tt.want)
		if said, _ := project.Tenter(t, "up", "--yes"); !strings.Contains(said, tt.want) || strings.Contains(said, falseLogin) {
			t.Errorf("with the address %s, tenter up said\n%s; want %q", tt.address, said, tt.want)
		}
	}
}

func TestNoSettingOfARepositoryLeadsAPushElsewhere(t *testing.T) {
	t.Parallel()
	project := tenttest.NewCamp(t, pushCommands)
	far, evil := newFarEnd(t), newFarEnd(t)
	far.logIn(t, project, falseLogin)
	main := project.MakeRepository(t, "main")
	farMain := far.add(t, "main.git", main)
	tenttest.Git(t, main, "checkout", "--quiet", "-b", "topic")
	base := filepath.Dir(project.Folder)
	// Each program leaves a file behind when it is started.
	shown := filepath.Join(base, "shown")
	planted := filepath.Join(base, "planted")
	script := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"+content+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	script(planted, "echo started >> "+shown+"; exit 1")
	// The answer names only a hook that the tent can read.
	hooks := filepath.Join(project.Folder, "hooks")
	script(filepath.Join(hooks, "pre-push"), "echo hooked >> "+shown+"; exit 1")
	// The user's own ssh does the work of the other machine itself. Its last argument is the command for that.
	ssh := filepath.Join(base, "yours", "ssh")
	script(ssh, `for last; do :; done; exec sh -c "$last"`)
	bySSH := "ssh://you@far.example.com" + farMain
	project.WriteHome(t, ".gitconfig", yourName+"[credential]\n\thelper = store\n[core]\n\tsshCommand = "+ssh+"\n")

	tests := []struct {
		name, value, address string
		// said is the setting that the answer names as unused, or the skipped hook.
		said string
	}{
		{"core.sshCommand", planted, bySSH, "core.sshcommand"},
		{"credential.helper", planted, "", "credential.helper"},
		{"core.hooksPath", hooks, "", "git hooks were skipped: pre-push"},
		{"url." + evil.URL + "/.insteadOf", far.URL + "/", "", "url." + evil.URL + "/.insteadof"},
		{"http.proxy", evil.URL, "", "http.proxy"},
		{"remote.origin.proxy", evil.URL, "", "remote.origin.proxy"},
		{"remote.origin.receivepack", planted, bySSH, "remote.origin.receivepack"},
	}
	wasUsed := func() bool {
		_, err := os.Stat(shown)
		used := err == nil || evil.reached.Swap(0) > 0
		_ = os.Remove(shown)
		return used
	}
	// The variable that says which settings of the machine a plain push reads.
	ofMachine := "GIT_CONFIG_NOSYSTEM=1"
	// plainPush pushes without the door, with the PATH given.
	plainPush := func(path string) tenttest.Finished {
		t.Helper()
		plain := exec.Command("git", "push", "origin", "topic")
		plain.Dir = main
		plain.Env = []string{"PATH=" + path, "HOME=" + project.Home, ofMachine, "GIT_TERMINAL_PROMPT=0"}
		return tenttest.Run(t, plain)
	}
	for i, tt := range tests {
		address := tt.address
		if address == "" {
			address = far.URL + "/main.git"
		}
		tenttest.Git(t, main, "config", "remote.origin.url", address)
		project.MustRun(t, "up", "--yes")
		tenttest.Git(t, main, "config", tt.name, tt.value)
		commitFiles(t, main, fmt.Sprintf("commit %d", i), "a")
		got := project.InTent(t, "main", "git push")
		mustHideLogin(t, got)
		if wasUsed() {
			t.Errorf("git push used %s of the repository", tt.name)
		}
		if got.Code != 0 || !strings.Contains(got.Errors, tt.said) || idOf(t, farMain, "topic") != idOf(t, main, "topic") {
			t.Errorf("with %s, git push ended with %d and said %q; want the branch sent, and %q", tt.name, got.Code, got.Errors, tt.said)
		}

		// Without the door, the same setting is used, so the test would see it.
		commitFiles(t, main, fmt.Sprintf("plain %d", i), "a")
		if ended := plainPush(os.Getenv("PATH")); !wasUsed() {
			t.Errorf("a plain git push did not use %s, so this test shows nothing: %s", tt.name, ended.Errors)
		}
		tenttest.Git(t, main, "config", "--unset-all", tt.name)
	}

	// An agent can write in a file of the project that the user's own settings include.
	// It can set the program there, or include a file that has it, such as one that an earlier tent left.
	tenttest.Git(t, main, "config", "remote.origin.url", far.URL+"/main.git")
	project.MustRun(t, "up", "--yes")
	left := filepath.Join(base, "left.gitconfig")
	named := "[credential]\n\thelper = " + planted + "\n"
	if err := os.WriteFile(left, []byte(named), 0o644); err != nil {
		t.Fatal(err)
	}
	project.WriteHome(t, ".gitconfig", yourName+"[credential]\n\thelper = store\n"+
		"[include]\n\tpath = "+filepath.Join(project.Folder, "team.gitconfig")+"\n")
	for i, written := range []string{named, "[include]\n\tpath = " + left + "\n"} {
		project.Write(t, "team.gitconfig", written)
		commitFiles(t, main, fmt.Sprintf("included %d", i), "a")
		before := idOf(t, farMain, "topic")
		got := project.InTent(t, "main", "git push")
		if wasUsed() {
			t.Errorf("git push used a file of the project that holds %q", written)
		}
		if got.Code == 0 || !strings.Contains(got.Errors, "team.gitconfig among your settings") || idOf(t, farMain, "topic") != before {
			t.Errorf("with the file %q in the project, git push ended with %d and said %q; want it refused", written, got.Code, got.Errors)
		}
		if ended := plainPush(os.Getenv("PATH")); !wasUsed() {
			t.Errorf("a plain git push did not use the file %q, so this test shows nothing: %s", written, ended.Errors)
		}
	}

	// The settings of the machine can include such a file too.
	machine := filepath.Join(base, "machine.gitconfig")
	included := "[include]\n\tpath = " + filepath.Join(project.Folder, "team.gitconfig") + "\n"
	if err := os.WriteFile(machine, []byte(included), 0o644); err != nil {
		t.Fatal(err)
	}
	project.WriteHome(t, ".gitconfig", yourName+"[credential]\n\thelper = store\n")
	project.Write(t, "team.gitconfig", named)
	ofMachine = "GIT_CONFIG_SYSTEM=" + machine
	variables := project.Variables
	project.Variables = append(project.Variables, ofMachine)
	// The daemon of the camp keeps the variables that it was started with.
	project.MustRun(t, "down", "--yes")
	project.MustRun(t, "up", "--yes")
	commitFiles(t, main, "of the machine", "a")
	before := idOf(t, farMain, "topic")
	got := project.InTent(t, "main", "git push")
	if wasUsed() {
		t.Error("git push used a file of the project that the settings of the machine include")
	}
	if got.Code == 0 || !strings.Contains(got.Errors, "team.gitconfig among your settings") || idOf(t, farMain, "topic") != before {
		t.Errorf("with a file of the project in the machine's settings, git push ended with %d and said %q; want it refused", got.Code, got.Errors)
	}
	if ended := plainPush(os.Getenv("PATH")); !wasUsed() {
		t.Errorf("a plain git push did not use the file of the machine's settings, so this test shows nothing: %s", ended.Errors)
	}
	ofMachine = "GIT_CONFIG_NOSYSTEM=1"
	project.Variables = variables

	// An agent can put a program in a folder of the project that stands in the user's PATH.
	bin := filepath.Join(project.Folder, "bin")
	script(filepath.Join(bin, "git-credential-planted"), "echo started >> "+shown)
	project.WriteHome(t, ".gitconfig", yourName+"[credential]\n\thelper = planted\n\thelper = store\n")
	path := bin + ":" + tenttest.SearchPath()
	project.Variables = append(project.Variables, "PATH="+path)
	// The daemon of the camp keeps the variables that it was started with.
	project.MustRun(t, "down", "--yes")
	project.MustRun(t, "up", "--yes")
	commitFiles(t, main, "searched", "a")
	got = project.InTent(t, "main", "git push")
	mustHideLogin(t, got)
	if wasUsed() {
		t.Error("git push started a program of a folder that the agent can write in")
	}
	if got.Code != 0 || idOf(t, farMain, "topic") != idOf(t, main, "topic") {
		t.Errorf("with a folder of the project in PATH, git push ended with %d and said %q; want the branch sent", got.Code, got.Errors)
	}
	commitFiles(t, main, "plain searched", "a")
	if ended := plainPush(path); !wasUsed() {
		t.Errorf("a plain git push did not search the folder, so this test shows nothing: %s", ended.Errors)
	}

	// A tent which does not say where its agent can write could have written in any folder.
	waiting := project.Command("run", "sh", "-c", "echo up && read line")
	input, err := waiting.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := waiting.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := waiting.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = input.Close()
		_ = waiting.Wait()
	})
	if _, err := bufio.NewReader(output).ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	silence(t, project)
	commitFiles(t, main, "silent", "a")
	before = idOf(t, farMain, "topic")
	got = project.InTent(t, "main", "git push")
	if got.Code == 0 || !strings.Contains(got.Errors, "does not say where its agent can write") || idOf(t, farMain, "topic") != before {
		t.Errorf("beside a silent tent, git push ended with %d and said %q; want it refused", got.Code, got.Errors)
	}
}

// silence takes out of the list of the project's one live tent the places in which its agent can write.
func silence(t *testing.T, project *tenttest.Project) {
	t.Helper()
	lists, err := filepath.Glob(filepath.Join(project.CampFolder(t), "tents", "*", "list"))
	if err != nil || len(lists) != 1 {
		t.Fatalf("the camp has the lists %v of tents; want one: %v", lists, err)
	}
	content, err := os.ReadFile(lists[0])
	if err != nil {
		t.Fatal(err)
	}
	var list map[string]json.RawMessage
	if err := json.Unmarshal(content, &list); err != nil {
		t.Fatal(err)
	}
	list["widest"] = json.RawMessage("[]")
	written, err := json.Marshal(list)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lists[0], written, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestPushSendsWhatWasJudgedAndEndsWithItsTent(t *testing.T) {
	t.Parallel()
	project := tenttest.NewCamp(t, pushCommands)
	far := newFarEnd(t)
	far.logIn(t, project, falseLogin)
	main := project.MakeRepository(t, "main")
	farMain := far.add(t, "main.git", main)
	tenttest.Git(t, main, "checkout", "--quiet", "-b", "topic")
	commitFiles(t, main, "judged", "a")
	judged := idOf(t, main, "topic")
	commitFiles(t, main, "later", "a")
	later := idOf(t, main, "topic")
	tenttest.Git(t, main, "reset", "--quiet", "--hard", judged)
	project.MustRun(t, "up", "--yes")

	move := func(*http.Request) {
		command := exec.Command("git", "update-ref", "refs/heads/topic", later)
		command.Dir = main
		if output, err := command.CombinedOutput(); err != nil {
			t.Errorf("the branch could not be moved: %v: %s", err, output)
		}
	}
	far.onPack.Store(&move)
	got := project.InTent(t, "main", "git push")
	if there := idOf(t, farMain, "topic"); got.Code != 0 || there != judged || !strings.Contains(got.Errors, "was moved meanwhile") {
		t.Errorf("git push ended with %d and said %q, and the branch there is at %s; want %s", got.Code, got.Errors, there, judged)
	}
	far.onPack.Store(nil)

	// The other end can repeat the login, and can take none.
	hook := filepath.Join(farMain, "hooks", "pre-receive")
	if err := os.MkdirAll(filepath.Dir(hook), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hook, []byte("#!/bin/sh\necho got "+falseLogin+" >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	got = project.InTent(t, "main", "git push")
	mustHideLogin(t, got)
	if got.Code == 0 || !strings.Contains(got.Errors, "the other end refused the branch") {
		t.Errorf("a push that is refused there ended with %d and said %q", got.Code, got.Errors)
	}
	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}
	const wrong = "wrong-login-51c2"
	far.logIn(t, project, wrong)
	// The login may be meant to come from the repository, which the answer must then say is not used.
	tenttest.Git(t, main, "config", "credential.helper", "own")
	got = project.InTent(t, "main", "git push")
	if got.Code == 0 || !strings.Contains(got.Errors, "asks nobody for a password") ||
		!strings.Contains(got.Errors, "were not used: credential.helper") || strings.Contains(got.Errors, wrong) {
		t.Errorf("with a wrong login, git push ended with %d and said %q", got.Code, got.Errors)
	}
	tenttest.Git(t, main, "config", "--unset", "credential.helper")
	far.logIn(t, project, falseLogin)

	// This end never answers, and tells when git has let go of it.
	came, left := make(chan struct{}, 1), make(chan struct{}, 1)
	hang := func(request *http.Request) {
		came <- struct{}{}
		// The server sees that the caller is gone only once it has read all that came.
		_, _ = request.Body.Read(make([]byte, 1<<20))
		<-request.Context().Done()
		left <- struct{}{}
	}
	far.onPack.Store(&hang)
	const longest = 30 * time.Second
	wait := func(what string, signal chan struct{}) {
		t.Helper()
		select {
		case <-signal:
		case <-time.After(longest):
			t.Fatalf("%s: nothing came of it in %v", what, longest)
		}
	}
	start := func() *exec.Cmd {
		t.Helper()
		command := project.Command("run", "git", "push")
		command.Dir = main
		if err := command.Start(); err != nil {
			t.Fatal(err)
		}
		wait("the push", came)
		return command
	}
	command := start()
	if err := command.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = command.Wait()
	wait("the end of the tent", left)

	// A killed daemon ends nothing, so the next one does.
	command = start()
	project.KillProgram(t)
	select {
	case <-left:
		t.Error("the push ended with the daemon, so this test shows nothing of the next one")
	default:
		project.MustRun(t, "up", "--yes")
		wait("tenter up after a killed daemon", left)
	}
	_ = command.Wait()

	project.StopPushAfter(t, time.Second)
	project.MustRun(t, "up", "--yes")
	got = project.InTent(t, "main", "git push")
	if got.Code != 128 || !strings.Contains(got.Errors, "had not ended after 1s") {
		t.Errorf("a push that takes too long ended with %d and said %q", got.Code, got.Errors)
	}
	// Each git that reaches another machine has a mark here for as long as it runs.
	marks, err := filepath.Glob(filepath.Join(project.CampFolder(t), "pushes", "*"))
	if err != nil || len(marks) > 0 {
		t.Errorf("after the time limit, the pushes %v still run: %v", marks, err)
	}
}
