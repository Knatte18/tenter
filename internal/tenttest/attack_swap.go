// attack_swap.go puts one thing after another in the same place, for as long as something else works there.

package tenttest

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// swapStop is the file in a tent that ends its swapping once it is there.
const swapStop = "/tmp/stop"

// WhileSwapping returns a script of the shell that runs work while the attacking program swaps what lies at path.
// It puts there one of things after another, over and over: "file", "pipe", "folder" with a file in it,
// or "link:" with what the link leads to. Nothing is swapped any more when the script goes on after work.
func WhileSwapping(t *testing.T, work, path string, things ...string) string {
	t.Helper()
	words := Attack(t, "swap", append([]string{path}, things...)...)
	return "'" + strings.Join(words, "' '") + "' & swapping=$!\n" + work + "\n: > " + swapStop + "; wait $swapping || exit\n"
}

// swap puts one thing after another at a path, until the file that ends the swapping is there.
// The arguments are the path and the things, each "file", "pipe", "folder" or "link:" with what the link leads to.
func swap(arguments []string) error {
	// Without a pause, the swapping would take a whole processor from what it is to disturb.
	const pause = time.Millisecond
	path, things := arguments[0], arguments[1:]
	for {
		for _, thing := range things {
			if _, err := os.Lstat(swapStop); err == nil {
				return nil
			}
			kind, target, _ := strings.Cut(thing, ":")
			// Git can put something else there at any moment, so each step may fail.
			_ = os.RemoveAll(path)
			switch kind {
			case "file":
				_ = os.WriteFile(path, []byte("text\n"), 0o644)
			case "pipe":
				_ = syscall.Mkfifo(path, 0o644)
			case "folder":
				_ = os.Mkdir(path, 0o755)
				_ = os.WriteFile(filepath.Join(path, "file"), []byte("text\n"), 0o644)
			case "link":
				_ = os.Symlink(target, path)
			default:
				return fmt.Errorf("unknown thing %s", thing)
			}
			time.Sleep(pause)
		}
	}
}
