// packs_test.go tests the copies of the shipped packs, and that their programs work in real tents.

package cli_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/tenter/internal/policy"
	"github.com/Knatte18/tenter/internal/tenttest"
)

func TestProgramsOfTheDefaultPackStart(t *testing.T) {
	t.Parallel()
	const programs = "/usr/bin"
	project := newCamp(t, "write: [.]")
	project.Variables = []string{"PATH=" + programs}
	file := filepath.Join(project.Folder, "_tenter", "packs", "default.yaml")
	content, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	pack, err := policy.ReadPack(file, content)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, command := range pack.Commands {
		// A machine need not have every program, such as rg.
		if _, err := os.Stat(filepath.Join(programs, command.Text)); err == nil {
			names = append(names, command.Text)
		}
	}
	// env gives 126 or 127 for a program that cannot be started, and so does a program that lacks a library.
	const tryAll = `for name in "$@"; do
		env "$name" --version > /dev/null 2>&1 < /dev/null
		[ $? -lt 126 ] || echo "$name"
	done
	env no-such-program 2> /dev/null || echo "tried $#"`
	got := run(t, project.Command(append([]string{"run", "sh", "-c", tryAll, "sh"}, names...)...))
	if !strings.HasPrefix(got.output, "tried ") || len(names) < 100 {
		t.Errorf("of %q, these do not start: %q\n%s", names, got.output, got.errors)
	}
}

func TestCopiesOfPacksAreFinishedAndKept(t *testing.T) {
	t.Parallel()
	project := newCamp(t, "write: [.]\npacks: [go]")
	file := filepath.Join(project.Folder, "_tenter", "packs", "go.yaml")
	move := filepath.Join(project.Folder, ".tenter", "move")
	shipped, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	const old = "read: [/old]\n"
	for _, finish := range [][]string{{"run", "true"}, {"up"}} {
		// This is what is left when the copying stops after the pack's folder and before its file.
		project.Write(t, "_tenter/packs/go.yaml", old)
		project.Write(t, ".tenter/move/go.yaml", string(shipped))
		mustRefuse(t, project, "the copying of a pack was cut off: run tenter up", "show")
		if content, err := os.ReadFile(file); err != nil || string(content) != old {
			t.Errorf("tenter show left %q, %v in the pack; want it unchanged", content, err)
		}
		mustRun(t, project, finish...)
		if content, err := os.ReadFile(file); err != nil || string(content) != string(shipped) {
			t.Errorf("tenter %v left %q, %v in the pack; want the shipped one", finish, content, err)
		}
		if _, err := os.Lstat(move); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("tenter %v left %s: %v", finish, move, err)
		}
	}

	project.Write(t, "_tenter/packs/go.yaml", old)
	own := filepath.Join(project.Folder, ".tenter", "packs", "go.yaml")
	if said := mustRun(t, project, "up"); !strings.Contains(said, "kept the pack go") || !strings.Contains(said, own) {
		t.Errorf("tenter up said %q; want the kept pack and %s named", said, own)
	}
	for path, want := range map[string]string{file: old, own: string(shipped)} {
		if content, err := os.ReadFile(path); err != nil || string(content) != want {
			t.Errorf("%s holds %q, %v after tenter up; want %q", path, content, err, want)
		}
	}
	if shown, _ := project.Tenter(t, "show"); !strings.Contains(shown, "  go  (not one that this tenter has shipped)\n") {
		t.Errorf("tenter show printed\n%s; want the changed pack marked", shown)
	}
}

func TestToolsOfTheShippedPacksWork(t *testing.T) {
	t.Parallel()
	const goProgram = "package main\n\nfunc main() { println(\"built\") }\n"
	const csharpProject = `<Project Sdk="Microsoft.NET.Sdk"><PropertyGroup>
		<OutputType>Exe</OutputType><TargetFramework>net10.0</TargetFramework>
	</PropertyGroup></Project>`
	useGit := "git status --short && git diff && git log --format=%s"
	tests := []struct {
		name, pack string
		// folder is where the tent starts, seen from the project.
		folder, script string
		// want holds what the script must write, in order.
		want []string
	}{
		{"git", "git", "repository", useGit, []string{" M file", "+after", "first"}},
		{"git in a worktree of a repository outside", "git", "worktree", useGit, []string{" M file", "+after", "first"}},
		{"go", "go", "go", "go build -o program . && ./program 2>&1", []string{"built"}},
		{"dotnet", "dotnet", "dotnet", "dotnet run", []string{"ran"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			project := tenttest.NewProject(t)
			project.Write(t, "_tenter/policy.yaml", "path: ..\nwrite: [.]\npacks: ["+tt.pack+"]")
			project.Write(t, "go/go.mod", "module example.com/program\n")
			project.Write(t, "go/main.go", goProgram)
			project.Write(t, "dotnet/program.csproj", csharpProject)
			project.Write(t, "dotnet/program.cs", `System.Console.WriteLine("ran");`)
			if tt.pack == "git" {
				far := filepath.Join(filepath.Dir(project.Folder), "far")
				for _, repository := range []string{far, filepath.Join(project.Folder, "repository")} {
					if err := os.Mkdir(repository, 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(repository, "file"), []byte("before\n"), 0o644); err != nil {
						t.Fatal(err)
					}
					tenttest.Git(t, repository, "init", "--quiet")
					tenttest.Git(t, repository, "add", "file")
					tenttest.Git(t, repository, "commit", "--quiet", "--message", "first")
				}
				tenttest.Git(t, far, "worktree", "add", "--quiet", filepath.Join(project.Folder, "worktree"))
				project.Write(t, tt.folder+"/file", "after\n")
			}
			mustRun(t, project, "up")
			command := project.Command("run", "sh", "-c", tt.script)
			command.Dir = filepath.Join(project.Folder, tt.folder)
			got := run(t, command)
			rest, isFound := got.output, got.code == 0
			for _, want := range tt.want {
				if isFound {
					_, rest, isFound = strings.Cut(rest, want)
				}
			}
			if !isFound {
				t.Errorf("%s ended with %d and wrote %q; want %q in it\n%s", tt.script, got.code, got.output, tt.want, got.errors)
			}
		})
	}
}
