// repo_test.go tests which folders count as repositories, worktrees and submodules, on what the real git makes.

package repo_test

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/Knatte18/tenter/internal/repo"
	"github.com/Knatte18/tenter/internal/tenttest"
)

func TestOnlyWhatGitMadeIsKnown(t *testing.T) {
	t.Parallel()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	at := func(name string) string { return filepath.Join(base, name) }
	for _, name := range []string{"lib", "main", "false", "pipe", "plain/deep"} {
		if err := os.MkdirAll(at(name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Git writes the name of the submodule's folder in quotes, since # and ; would begin a comment.
	const module = "in #1; \"x\""
	git := func(folder string, arguments ...string) { tenttest.Git(t, at(folder), arguments...) }
	git("lib", "init", "-q")
	git("lib", "commit", "-q", "--allow-empty", "-m", "first")
	git("main", "init", "-q")
	git("main", "submodule", "--quiet", "add", at("lib"), module)
	git("main", "commit", "-q", "-m", "first")
	git("main", "worktree", "add", "-q", at("tree"))
	git("tree", "submodule", "--quiet", "update", "--init")
	git(".", "clone", "-q", "--bare", at("main"), "bare.git")
	git("bare.git", "worktree", "add", "-q", at("bare.git/inner"), "-b", "inner")
	git("main/"+module, "worktree", "add", "-q", at("module-tree"))
	if err := os.WriteFile(at("false/.git"), []byte("gitdir: "+at("main/.git/worktrees/tree")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(at("pipe/.git"), 0o644); err != nil {
		t.Fatal(err)
	}

	mainModule := at("main/.git/modules/" + module)
	treeModule := at("main/.git/worktrees/tree/modules/" + module)
	gitFolders := []string{at("main/.git"), at("main/.git/worktrees/tree")}
	tests := []struct {
		folder string
		// want is empty for a folder that is not known.
		want repo.Checkout
		top  string
	}{
		{"main", repo.Checkout{GitFolder: at("main/.git"), CommonFolder: at("main/.git")}, "main"},
		{"tree", repo.Checkout{GitFolder: at("main/.git/worktrees/tree"), CommonFolder: at("main/.git")}, "main"},
		{"main/" + module, repo.Checkout{GitFolder: mainModule, CommonFolder: mainModule}, "main/" + module},
		{"tree/" + module, repo.Checkout{GitFolder: treeModule, CommonFolder: treeModule}, "tree/" + module},
		{"module-tree", repo.Checkout{GitFolder: mainModule + "/worktrees/module-tree", CommonFolder: mainModule}, "main/" + module},
		{"bare.git/inner", repo.Checkout{GitFolder: at("bare.git/worktrees/inner"), CommonFolder: at("bare.git")}, "bare.git"},
		{"bare.git", repo.Checkout{}, "bare.git"},
		{"bare.git/refs", repo.Checkout{}, "bare.git"},
		{"false", repo.Checkout{}, "false"},
		{"pipe", repo.Checkout{}, "pipe"},
		{"plain/deep", repo.Checkout{}, "plain/deep"},
	}
	for _, tt := range tests {
		folder := at(tt.folder)
		got, isKnown := repo.Repository(folder)
		if !isKnown {
			got, isKnown = repo.Worktree(folder)
		}
		if !isKnown {
			got, isKnown = repo.Submodule(folder, gitFolders)
		}
		want := tt.want
		if want != (repo.Checkout{}) {
			want.Folder = folder
		}
		if got != want || isKnown != (want != repo.Checkout{}) {
			t.Errorf("%s is known as %q, %t; want %q", tt.folder, got, isKnown, want)
		}
		if got := repo.TopFolder(folder); got != at(tt.top) {
			t.Errorf("TopFolder(%s) = %s; want %s", tt.folder, got, at(tt.top))
		}
	}
	if _, isKnown := repo.Submodule(at("main/"+module), []string{at("lib/.git")}); isKnown {
		t.Error("a submodule of a repository that is not given is known")
	}
}
