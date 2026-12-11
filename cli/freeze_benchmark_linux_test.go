//go:build linux

// freeze_benchmark_linux_test.go measures one `tenter freeze` of a generated tree held by a live git_check start.

package cli

import (
	"path/filepath"
	"testing"

	"github.com/Knatte18/tenter/internal/gitchecktest"
	"github.com/Knatte18/tenter/templates"
)

// BenchmarkFreezeOfAGeneratedTree times the whole run of the verb, from its hold request to its exit after the thaw.
// The start's tree holds 100,000 files in 10,000 directories, 10 of them nested repositories.
// The verb's command reads the start's cgroup.events and succeeds only when it shows the start frozen.
func BenchmarkFreezeOfAGeneratedTree(b *testing.B) {
	requireRestriction(b)
	requireGit(b)
	root, err := filepath.EvalSymlinks(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	tree := filepath.Join(root, "tree")
	gitchecktest.GenerateTree(b, tree)
	hostGit(b, root, "init", "-q", "--initial-branch=main", tree)
	minimal, _ := templates.Lookup("minimal")
	start := startWatchedStart(b, string(minimal), root, tree, "echo ready\nread line <\"$2\"\nexit 0\n")
	readReady(b, start.output)
	_, entry := registrationNaming(b, tree)
	events := filepath.Join(entry.Cgroup, "cgroup.events")

	for b.Loop() {
		got := runFreezeVerb(b, root, nil, tree, "grep", "-x", "frozen 1", events)
		if got.status != 0 {
			b.Fatalf("the verb exited with %d and %q; want 0", got.status, got.stderr)
		}
	}

	releaseFifo(b, start.fifo)
	if status := start.wait(b); status != 0 {
		b.Errorf("the start exited with %d; want 0", status)
	}
}
