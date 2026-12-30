// false_bwrap.go puts a stand-in for bwrap in place.
// It changes files after tenter has opened them, and before they are mounted.

package tenttest

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// RunWhenOpened makes each later tent run a shell script between opening what it mounts and mounting it.
// The script starts in the project's folder, with the PATH of the session, and can run several times for one tent.
// The camp must be started before, and the tents must not use the git doorman, whose rooms would run the script too.
// The test fails when the script has not run to its end once.
func (project *Project) RunWhenOpened(t *testing.T, script string) {
	t.Helper()
	bwrap, err := exec.LookPath("bwrap")
	if err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(project.Machine, "false-bwrap")
	if err := os.Mkdir(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	// A failed script would otherwise look like a tent that bwrap refused to make.
	done := filepath.Join(folder, "done")
	t.Cleanup(func() {
		if _, err := os.Stat(done); err != nil {
			t.Errorf("%q has not run while a tent was made: %v", script, err)
		}
	})
	// Tenter starts bwrap in / and without variables, and the real one must start the same way.
	content := fmt.Sprintf(`#!/bin/sh -e
(
cd %s
export PATH=%s
%s
)
: > %s
exec %s "$@"
`, shellWord(project.Folder), shellWord(os.Getenv("PATH")), script, shellWord(done), shellWord(bwrap))
	if err := os.WriteFile(filepath.Join(folder, "bwrap"), []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	project.Variables = append(project.Variables, "PATH="+folder+":"+SearchPath())
}

// shellWord returns text as one word of a shell script.
func shellWord(text string) string {
	return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'"
}
