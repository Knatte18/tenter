// attack_memory.go uses more memory than a tent may have: in the program itself, and in files that lie in memory.

package tenttest

import (
	"fmt"
	"io"
	"os"
	"runtime"
	"strconv"
)

// mebibyte is the unit of the sizes that these attacks take.
const mebibyte = 1 << 20

// useMemory uses as many mebibytes as its argument says, writes that it is done, and holds them until its input ends.
func useMemory(arguments []string) error {
	size, err := strconv.Atoi(arguments[0])
	if err != nil {
		return err
	}
	held := make([]byte, size*mebibyte)
	// The kernel gives a page only once it is written to.
	for at := 0; at < len(held); at += os.Getpagesize() {
		held[at] = 1
	}
	fmt.Println("done")
	_, err = io.Copy(io.Discard, os.Stdin)
	runtime.KeepAlive(held)
	return err
}

// fillFile writes as many mebibytes as its second argument says to the file in its first, and then that it is done.
func fillFile(arguments []string) error {
	size, err := strconv.Atoi(arguments[1])
	if err != nil {
		return err
	}
	file, err := os.Create(arguments[0])
	if err != nil {
		return err
	}
	content := make([]byte, mebibyte)
	for range size {
		if _, err := file.Write(content); err != nil {
			return err
		}
	}
	if err := file.Close(); err != nil {
		return err
	}
	fmt.Println("done")
	return nil
}
