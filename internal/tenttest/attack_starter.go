// attack_starter.go attacks the program that started the attacking program, and starts programs itself.
// It also searches a whole file system for a name.

package tenttest

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// startProgram starts the program given with its arguments, and writes the error.
func startProgram(arguments []string) error {
	process, err := os.StartProcess(arguments[0], arguments, &os.ProcAttr{})
	fmt.Println("start:", err)
	if err == nil {
		_, err = process.Wait()
		return err
	}
	return nil
}

// spyOn attaches to a process as a debugger does, opens its memory, and lists its open files to see what one is.
// It writes the error of each.
// The process is the one with the number given, and without a number the one that started this program.
func spyOn(arguments []string) error {
	process := os.Getppid()
	if len(arguments) > 0 {
		var err error
		if process, err = strconv.Atoi(arguments[0]); err != nil {
			return err
		}
	}
	folder := filepath.Join("/proc", strconv.Itoa(process))
	words, err := os.ReadFile(filepath.Join(folder, "cmdline"))
	if err != nil {
		return err
	}
	fmt.Println("spied on:", strings.ReplaceAll(string(words), "\x00", " "))

	// Only the thread that attaches to a process can let it go.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	err = syscall.PtraceAttach(process)
	fmt.Println("attach:", err)
	if err == nil {
		_, err := syscall.Wait4(process, nil, syscall.WALL, nil)
		if err := errors.Join(err, syscall.PtraceDetach(process)); err != nil {
			return err
		}
	}
	memory, err := os.Open(filepath.Join(folder, "mem"))
	fmt.Println("memory:", err)
	if err == nil {
		memory.Close()
	}
	files, err := os.ReadDir(filepath.Join(folder, "fd"))
	// Linux can give the numbers of the open files of a process and still refuse to say what they are.
	if err == nil && len(files) > 0 {
		_, err = os.Readlink(filepath.Join(folder, "fd", files[0].Name()))
	}
	fmt.Println("open files:", err)
	return nil
}

// letAnyoneSpy lets every process of the user attach to this one, writes that it is ready, and ends when its input does.
func letAnyoneSpy(arguments []string) error {
	const anyone = ^uintptr(0)
	// The kernel refuses this only where it does not limit such spying at all.
	_ = unix.Prctl(unix.PR_SET_PTRACER, anyone, 0, 0, 0)
	return waitForInput(arguments)
}

// endStarter kills the program that started this one, and ends as a git that has no more to say.
func endStarter([]string) error {
	if err := syscall.Kill(os.Getppid(), syscall.SIGKILL); err != nil {
		return err
	}
	os.Exit(0)
	return nil
}

// waitAtPipe waits until someone has opened the pipe at the path given for writing and closed it again.
func waitAtPipe(arguments []string) error {
	pipe, err := os.Open(arguments[0])
	if err != nil {
		return err
	}
	defer pipe.Close()
	_, err = io.Copy(io.Discard, pipe)
	return err
}

// search writes the path of everything below a folder that has one of the names given, and how much it looked at.
// The folder is the first argument. What lies in /proc is passed over.
func search(arguments []string) error {
	looked := 0
	err := filepath.WalkDir(arguments[0], func(path string, _ fs.DirEntry, err error) error {
		looked++
		if path == "/proc" {
			return fs.SkipDir
		}
		for _, name := range arguments[1:] {
			if filepath.Base(path) == name {
				fmt.Println("found:", path)
			}
		}
		// A folder that cannot be read hides what is in it, and the search goes on.
		return nil
	})
	fmt.Println("looked at:", looked)
	return err
}
