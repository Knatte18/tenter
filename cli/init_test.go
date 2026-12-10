// init_test.go runs tenter init in a child copy of the test binary, each run against a config directory of its own.

package cli

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/tenter/internal/configdir"
	"github.com/Knatte18/tenter/templates"
	"github.com/Knatte18/tenter/tenter"
)

func TestInitWritesATemplateIntoTheConfigDirectoryOrRefusesWritingNothing(t *testing.T) {
	t.Parallel()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	minimal, _ := templates.Lookup("minimal")
	claudeCode, _ := templates.Lookup("claude-code")
	ownGrants := systemGrants + policySections(tenter.LocalTCPDeny, "PATH")
	ownTemplate := writeTestFile(t, dir, "own.yaml", ownGrants, 0o600)
	noGrant := writeTestFile(t, dir, "no-grant.yaml", "grants: {}\n"+policySections(tenter.LocalTCPDeny, "PATH"), 0o600)
	existing := filepath.Join(dir, "existing")
	if err := os.Mkdir(existing, 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, existing, configdir.GrantsFileName, "kept\n", 0o600)
	tests := []struct {
		name string
		// configDir is the directory TENTER_CONFIG_DIR names.
		configDir string
		args      []string
		// wantFile is the grants file's content after the run, or empty for a run that leaves configDir missing.
		wantFile string
		// wantStderr is the line of a refusal, or empty for a run that writes the file.
		wantStderr string
	}{
		{
			name: "DefaultIsMinimalAndAMissingDirectoryIsCreated", configDir: filepath.Join(dir, "missing", "_tenter"),
			args: []string{"init"}, wantFile: string(minimal),
		},
		{
			name: "NamedTemplate", configDir: filepath.Join(dir, "named"),
			args: []string{"init", "--template", "claude-code"}, wantFile: string(claudeCode),
		},
		{
			name: "PathHoldingASlashIsAFile", configDir: filepath.Join(dir, "own"),
			args: []string{"init", "--template", ownTemplate}, wantFile: ownGrants,
		},
		{
			name: "ExistingGrantsFileIsRefused", configDir: existing, args: []string{"init"}, wantFile: "kept\n",
			wantStderr: "tenter: " + filepath.Join(existing, configdir.GrantsFileName) + " already exists; " +
				"init writes a new grants file alone, so edit that one, or name another config directory with TENTER_CONFIG_DIR\n",
		},
		{
			name: "UnknownTemplateIsRefused", configDir: filepath.Join(dir, "unknown"),
			args: []string{"init", "--template", "emacs"},
			wantStderr: `tenter: no template is named "emacs"; ` +
				"name one of claude-code, codex, minimal, or a file by a path holding /\n",
		},
		{
			name: "FileThatIsNoGrantsFileIsRefused", configDir: filepath.Join(dir, "no-grant"),
			args:       []string{"init", "--template", noGrant},
			wantStderr: "tenter: the grants file " + noGrant + " holds no grant; nothing was written\n",
		},
		{
			name: "ArgumentIsAUsageError", configDir: filepath.Join(dir, "argument"), args: []string{"init", "minimal"},
			wantStderr: `tenter: unknown command "minimal" for "tenter init"; usage: tenter init [--template <name or file>]` +
				"\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			grantsFile := filepath.Join(tt.configDir, configdir.GrantsFileName)
			want := tenterResult{
				stdout: "wrote " + grantsFile + "\nnext: edit it, commit it, " +
					"run tenter approve from a terminal outside tenter, then tenter run\n",
			}
			if tt.wantStderr != "" {
				want = tenterResult{stderr: tt.wantStderr, status: exitRefused}
			}

			got := runTenterChild(t, withConfigDir(os.Environ(), tt.configDir), tt.args...)

			if got != want {
				t.Errorf("tenter %q left %+v; want %+v", tt.args, got, want)
			}
			if tt.wantFile == "" {
				if _, err := os.Lstat(tt.configDir); !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("the config directory %s exists after the run (%v); want it missing", tt.configDir, err)
				}
				return
			}
			checkFileContent(t, grantsFile, tt.wantFile)
		})
	}
}
