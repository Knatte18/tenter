// ownfile.go starts a program by way of tenter's own file.
// That file first does to its process what only the process itself can do, and then becomes the program.

package inside

import (
	"encoding/binary"
	"errors"
	"io"
	"os"
	"syscall"
)

// reportNumber is the number of the open file where that process writes why it could not become the program.
const reportNumber = 3

// startByOwnFile starts the program at path by way of tenter's own file at ownFile, and returns its process id.
// word is the first argument that tells what to do before the program takes over.
// arguments begin with the name of the program, and attributes must give it exactly three open files.
func startByOwnFile(ownFile, word, path string, arguments []string, attributes *syscall.ProcAttr) (int, error) {
	report, theirReport, err := os.Pipe()
	if err != nil {
		return 0, err
	}
	defer report.Close()
	attributes.Files = append(attributes.Files, theirReport.Fd())
	process, err := syscall.ForkExec(ownFile, append([]string{ownFile, word, path}, arguments...), attributes)
	theirReport.Close()
	if err != nil {
		return 0, err
	}
	var number uint32
	err = binary.Read(report, binary.LittleEndian, &number)
	if errors.Is(err, io.EOF) {
		// The kernel closed the other end when the program took over.
		return process, nil
	} else if err != nil {
		return 0, err
	}
	_, _ = syscall.Wait4(process, nil, 0, nil)
	return 0, syscall.Errno(number)
}

// becomeAfter calls prepare, and turns this process into the program at path.
// It returns an exit code only when that fails.
func becomeAfter(prepare func() error, path string, arguments []string) int {
	report := os.NewFile(reportNumber, "report")
	err := prepare()
	if err == nil {
		err = KeepFilesFromPrograms()
	}
	if err == nil {
		err = syscall.Exec(path, arguments, os.Environ())
	}
	// When this fails, the first program is gone, and the tent ends too.
	_ = binary.Write(report, binary.LittleEndian, notStarted(err).Number)
	return exitFailed
}
