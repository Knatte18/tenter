// gitsettings_test.go tests with the real git which settings are read, and that no git folder holds the reading up.

package gitsettings_test

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/tenter/internal/gitsettings"
	"github.com/Knatte18/tenter/internal/tenttest"
)

// newReader returns a reader for a user without settings, and the looked-up folder around the home folder.
// Its variables are those in the map.
func newReader(t *testing.T, variables map[string]string) (reader gitsettings.Reader, base string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	return gitsettings.Reader{Git: git, Home: filepath.Join(base, "home"), Limit: time.Minute,
		Variable: func(name string) (string, bool) {
			value, isSet := variables[name]
			return value, isSet
		}}, base
}

// write puts content in the file at path, and makes the folders it lies in.
func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestYourSettingsCountAsGitWouldReadThem(t *testing.T) {
	t.Parallel()
	variables := map[string]string{}
	reader, base := newReader(t, variables)
	write(t, reader.Home+"/.config/git/config", "[user]\n\tname = second\n\temail = second@example.com\n[author]\n\tname = Writer\n")
	write(t, reader.Home+"/.gitconfig", "[user]\n\tname = first\n[committer]\n\tname =\n[core]\n\tpager = less\n"+
		"[includeIf \"gitdir:"+base+"/work/\"]\n\tpath = work\n")
	write(t, reader.Home+"/work", "[user]\n\temail = work@example.com\n[core]\n\texcludesFile = ~/at-work\n")
	write(t, base+"/plain/other", "[user]\n\tname = \"a \\\"b\\\" \\\\ c\"\n[core]\n\texcludesFile = ignored\n")
	if err := os.Mkdir(filepath.Join(base, "work"), 0o755); err != nil {
		t.Fatal(err)
	}
	tenttest.Git(t, base, "init", "--quiet", "work/shop")
	tenttest.Git(t, base+"/work/shop", "config", "user.name", "of the repository")
	tenttest.Git(t, base+"/work/shop", "commit", "--quiet", "--allow-empty", "--message", "first")
	tenttest.Git(t, base+"/work/shop", "worktree", "add", "--quiet", base+"/work/tree")
	write(t, base+"/work/shop/deep/file", "")

	atWork := gitsettings.Settings{"user.name": "first", "user.email": "work@example.com", "author.name": "Writer"}
	tests := []struct {
		name, folder string
		// global is the value of GIT_CONFIG_GLOBAL, which is not set when it is empty.
		global string
		want   gitsettings.Settings
		// ignore is the ignore file, seen from base.
		ignore string
	}{
		{name: "no repository", folder: "plain", ignore: "home/.config/git/ignore",
			want: gitsettings.Settings{"user.name": "first", "user.email": "second@example.com", "author.name": "Writer"}},
		{name: "below the top of a repository", folder: "work/shop/deep", want: atWork, ignore: "home/at-work"},
		{name: "worktree", folder: "work/tree", want: atWork, ignore: "home/at-work"},
		{name: "another file", folder: "plain", global: "other", ignore: "plain/ignored",
			want: gitsettings.Settings{"user.name": `a "b" \ c`}},
		{name: "missing file", folder: "plain", global: "missing", want: gitsettings.Settings{}, ignore: "home/.config/git/ignore"},
	}
	for _, tt := range tests {
		delete(variables, "GIT_CONFIG_GLOBAL")
		if tt.global != "" {
			variables["GIT_CONFIG_GLOBAL"] = tt.global
		}
		if got, err := reader.Read(filepath.Join(base, tt.folder)); err != nil || !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s: Read gave %q, %v; want %q", tt.name, got, err, tt.want)
		}
		ignore, err := reader.IgnoreFile(filepath.Join(base, tt.folder))
		if want := filepath.Join(base, tt.ignore); err != nil || ignore != want {
			t.Errorf("%s: IgnoreFile gave %q, %v; want %q", tt.name, ignore, err, want)
		}
	}

	delete(variables, "GIT_CONFIG_GLOBAL")
	if err := os.Chmod(reader.Home+"/.config/git/config", 0); err != nil {
		t.Fatal(err)
	}
	want := gitsettings.Settings{"user.name": "first"}
	got, err := reader.Read(filepath.Join(base, "plain"))
	if !errors.Is(err, fs.ErrPermission) || !reflect.DeepEqual(got, want) {
		t.Errorf("beside a file that may not be read, Read gave %q, %v; want %q and the refusal", got, err, want)
	}
}

func TestNoGitFolderHoldsTheReadingUp(t *testing.T) {
	t.Parallel()
	reader, base := newReader(t, nil)
	write(t, reader.Home+"/.gitconfig", "[user]\n\tname = me\n[includeIf \"onbranch:x\"]\n\tpath = none\n")
	for _, name := range []string{"HEAD", "config", "commondir", "config.worktree", "packed-refs", "included"} {
		tenttest.Git(t, base, "init", "--quiet", name)
		pipe := filepath.Join(base, name, ".git", name)
		if err := os.RemoveAll(pipe); err != nil {
			t.Fatal(err)
		}
		if err := syscall.Mkfifo(pipe, 0o644); err != nil {
			t.Fatal(err)
		}
		reader, want := reader, pipe+" must be an ordinary file"
		if name == "included" {
			write(t, filepath.Join(base, name, ".git", "config"), "[include]\n\tpath = included\n")
			reader.Limit, want = 200*time.Millisecond, "after 200ms"
		}
		// Without HEAD or with a commondir, the folder is no repository, and git never looks at it.
		if name == "HEAD" || name == "commondir" {
			if got, err := reader.Read(filepath.Join(base, name)); err != nil || got["user.name"] != "me" {
				t.Errorf("with a pipe as %s, Read gave %q, %v; want the name", name, got, err)
			}
			continue
		}
		if _, err := reader.Read(filepath.Join(base, name)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("with a pipe as %s, the error is %v; want it to hold %q", name, err, want)
		}
	}
}
