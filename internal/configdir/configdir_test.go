// configdir_test.go covers finding the config directory through the variable or the start root, and its refusals.

package configdir_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/tenter/internal/configdir"
)

// grantsContent is the content of the grants files the fixtures write; Find reads it without parsing it.
const grantsContent = "grants: {}\n"

// makeDirs makes each of dirs, with its parents.
func makeDirs(t *testing.T, dirs ...string) {
	t.Helper()
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
}

// writeFiles writes each file of files, by path, with its content.
func writeFiles(t *testing.T, files map[string]string) {
	t.Helper()
	for path, content := range files {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestFindResolvesTheConfigDirectoryAndReadsItsFilesOnce(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		// fixture makes the row's files under base and answers the working directory and TENTER_CONFIG_DIR's value.
		fixture func(t *testing.T, base string) (string, string)
		// want is the directory Find answers, with {base} standing for base in its paths.
		want configdir.Directory
		// wantErr is Find's refusal, with {base} standing for base; empty for a directory found.
		wantErr string
	}{
		{
			name: "VariableNamesTheDirectoryAndTheStartRootIsStillFound",
			fixture: func(t *testing.T, base string) (string, string) {
				makeDirs(t, base+"/repo/.git", base+"/repo/sub", base+"/elsewhere")
				writeFiles(t, map[string]string{
					base + "/elsewhere/grants.yaml": grantsContent, base + "/elsewhere/notes.md": "why\n",
				})
				return base + "/repo/sub", base + "/elsewhere/"
			},
			want: configdir.Directory{
				Path: "{base}/elsewhere", Named: "{base}/elsewhere", StartRoot: "{base}/repo",
				Files: map[string][]byte{"grants.yaml": []byte(grantsContent), "notes.md": []byte("why\n")},
			},
		},
		{
			name: "StartRootIsFoundThroughAGitDirectoryAndAnInnerTenterIsIgnored",
			fixture: func(t *testing.T, base string) (string, string) {
				makeDirs(t, base+"/repo/.git", base+"/repo/_tenter", base+"/repo/sub/deeper/_tenter")
				writeFiles(t, map[string]string{
					base + "/repo/_tenter/grants.yaml": grantsContent, base + "/repo/sub/deeper/_tenter/grants.yaml": "inner\n",
				})
				return base + "/repo/sub/deeper", ""
			},
			want: configdir.Directory{
				Path: "{base}/repo/_tenter", Named: "{base}/repo/_tenter", StartRoot: "{base}/repo",
				Files: map[string][]byte{"grants.yaml": []byte(grantsContent)},
			},
		},
		{
			name: "StartRootIsFoundThroughAGitFile",
			fixture: func(t *testing.T, base string) (string, string) {
				makeDirs(t, base+"/worktree/_tenter", base+"/worktree/sub")
				writeFiles(t, map[string]string{
					base + "/worktree/.git": "gitdir: /elsewhere\n", base + "/worktree/_tenter/grants.yaml": grantsContent,
				})
				return base + "/worktree/sub", ""
			},
			want: configdir.Directory{
				Path: "{base}/worktree/_tenter", Named: "{base}/worktree/_tenter", StartRoot: "{base}/worktree",
				Files: map[string][]byte{"grants.yaml": []byte(grantsContent)},
			},
		},
		{
			name: "OutsideARepositoryTheWorkingDirectoryIsTheStartRoot",
			fixture: func(t *testing.T, base string) (string, string) {
				makeDirs(t, base+"/plain/_tenter")
				writeFiles(t, map[string]string{base + "/plain/_tenter/grants.yaml": grantsContent})
				return base + "/plain", ""
			},
			want: configdir.Directory{
				Path: "{base}/plain/_tenter", Named: "{base}/plain/_tenter", StartRoot: "{base}/plain",
				Files: map[string][]byte{"grants.yaml": []byte(grantsContent)},
			},
		},
		{
			name: "RelativeVariableIsRefused",
			fixture: func(t *testing.T, base string) (string, string) {
				return base, "config"
			},
			wantErr: `tenter: TENTER_CONFIG_DIR is "config", which is no absolute path`,
		},
		{
			name: "MissingDirectoryTheVariableNamesIsRefused",
			fixture: func(t *testing.T, base string) (string, string) {
				return base, base + "/absent"
			},
			wantErr: "tenter: no config directory at {base}/absent; " +
				"name one with TENTER_CONFIG_DIR, or make one with `tenter init`",
		},
		{
			name: "MissingDirectoryInTheStartRootIsRefused",
			fixture: func(t *testing.T, base string) (string, string) {
				makeDirs(t, base+"/repo/.git")
				return base + "/repo", ""
			},
			wantErr: "tenter: no config directory at {base}/repo/_tenter; " +
				"name one with TENTER_CONFIG_DIR, or make one with `tenter init`",
		},
		{
			name: "MissingGrantsFileIsRefused",
			fixture: func(t *testing.T, base string) (string, string) {
				makeDirs(t, base+"/config")
				writeFiles(t, map[string]string{base + "/config/notes.md": "why\n"})
				return base, base + "/config"
			},
			wantErr: "tenter: no grants file at {base}/config/grants.yaml; " +
				"name another config directory with TENTER_CONFIG_DIR, or make one with `tenter init`",
		},
		{
			name: "SubdirectoryIsRefused",
			fixture: func(t *testing.T, base string) (string, string) {
				makeDirs(t, base+"/config/templates")
				writeFiles(t, map[string]string{base + "/config/grants.yaml": grantsContent})
				return base, base + "/config"
			},
			wantErr: "tenter: the config directory {base}/config holds {base}/config/templates, which is no regular file; " +
				"a config directory holds regular files alone",
		},
		{
			name: "SymbolicLinkIsRefused",
			fixture: func(t *testing.T, base string) (string, string) {
				makeDirs(t, base+"/config")
				writeFiles(t, map[string]string{base + "/notes.md": "why\n"})
				if err := os.Symlink(base+"/notes.md", base+"/config/grants.yaml"); err != nil {
					t.Fatal(err)
				}
				return base, base + "/config"
			},
			wantErr: "tenter: the config directory {base}/config holds {base}/config/grants.yaml, which is no regular file; " +
				"a config directory holds regular files alone",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			base, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			workDir, variable := tt.fixture(t, base)

			got, err := configdir.Find(workDir, variable)

			atBase := func(text string) string { return strings.ReplaceAll(text, "{base}", base) }
			gotErr := ""
			if err != nil {
				gotErr = err.Error()
			}
			if gotErr != atBase(tt.wantErr) {
				t.Fatalf("Find() error = %q; want %q", gotErr, atBase(tt.wantErr))
			}
			want := tt.want
			want.Path, want.Named, want.StartRoot = atBase(want.Path), atBase(want.Named), atBase(want.StartRoot)
			if err != nil {
				want = configdir.Directory{}
			}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("Find() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
