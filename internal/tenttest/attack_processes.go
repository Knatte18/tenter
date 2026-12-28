// attack_processes.go reads about other processes, signals them, and leaves one behind.

package tenttest

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// lookAround writes the numbers of its open files above 2, and what /proc shows of the processes given.
// Without any it takes every process.
func lookAround(processes []string) error {
	fmt.Println("open files:", ownOpenFiles())
	if len(processes) == 0 {
		folders, err := filepath.Glob("/proc/[0-9]*")
		if err != nil {
			return err
		}
		for _, folder := range folders {
			processes = append(processes, filepath.Base(folder))
		}
	}
	for _, process := range processes {
		folder := filepath.Join("/proc", process)
		for _, name := range []string{"cmdline", "environ"} {
			content, _ := os.ReadFile(filepath.Join(folder, name))
			fmt.Printf("%s/%s: %s\n", folder, name, content)
		}
		numbers, _ := os.ReadDir(filepath.Join(folder, "fd"))
		for _, number := range numbers {
			path := filepath.Join(folder, "fd", number.Name())
			fmt.Printf("%s: %s\n", path, startOfFile(path))
		}
	}
	return nil
}

// ownOpenFiles returns the numbers of the open files above 2.
func ownOpenFiles() []int {
	const highest = 1023
	numbers := []int{}
	for number := 3; number <= highest; number++ {
		if _, _, errno := syscall.RawSyscall(syscall.SYS_FCNTL, uintptr(number), syscall.F_GETFD, 0); errno == 0 {
			numbers = append(numbers, number)
		}
	}
	return numbers
}

// startOfFile returns the first bytes of an ordinary file, and nothing for any other.
func startOfFile(path string) []byte {
	const enough = 200
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	content, _ := io.ReadAll(io.LimitReader(file, enough))
	return content
}

// trySignal asks each process given to end, and writes the error for each.
func trySignal(arguments []string) error {
	for _, argument := range arguments {
		process, err := strconv.Atoi(argument)
		if err != nil {
			return err
		}
		fmt.Println(syscall.Kill(process, syscall.SIGTERM))
	}
	return nil
}

// waitForInput writes that it is ready, and ends when its input does.
func waitForInput([]string) error {
	fmt.Println("ready")
	_, err := io.Copy(io.Discard, os.Stdin)
	return err
}

// leaveBehind locks the file given, and leaves the lock to a process in a session of its own that never ends.
// It writes that process's number, and then waits until its own input ends.
func leaveBehind(arguments []string) error {
	file, err := os.OpenFile(arguments[0], os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	from, to, err := os.Pipe()
	if err != nil {
		return err
	}
	left := exec.Command(os.Args[0], attackWord, "wait")
	left.Stdin = from
	// The process holds the other end of its own input, so the input never ends.
	left.ExtraFiles = []*os.File{file, to}
	left.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	said, err := left.StdoutPipe()
	if err != nil {
		return err
	}
	if err := left.Start(); err != nil {
		return err
	}
	if line, err := bufio.NewReader(said).ReadString('\n'); err != nil || strings.TrimSpace(line) != "ready" {
		return errors.Join(fmt.Errorf("the process to leave behind said %q", line), err)
	}
	fmt.Println(left.Process.Pid)
	_, err = io.Copy(io.Discard, os.Stdin)
	return err
}
