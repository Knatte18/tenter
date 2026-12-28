// serve.go lets the first program run one program after the other, each of which can start no other.

package inside

import (
	"bytes"
	"encoding/binary"
	"encoding/gob"
	"errors"
	"io"
	"os"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/tenter/internal/filter"
)

// aloneArgument is the first argument that makes tenter's own file give up starting processes, and become a program.
const aloneArgument = "lone-program-in-the-tent"

// filesOfProgram is how many open files come with an order.
const filesOfProgram = 3

// sizeOfSize is how many bytes the size of an order takes.
const sizeOfSize = 4

// Order says what a first program that serves runs next.
type Order struct {
	// Path is the full path of the program in the tent.
	Path string
	// Arguments begin with the name of the program.
	Arguments []string
	// Environment holds each variable as NAME=value.
	Environment []string
	// Folder is where the program starts.
	Folder string
}

// Send writes the order to the first program, with the input, output and errors that the program gets.
// The first program must serve, and must have answered the order before.
// Its answer is Ended, or NotStarted when the program never ran.
func (order Order) Send(socket *os.File, files [filesOfProgram]*os.File) error {
	var content bytes.Buffer
	if err := gob.NewEncoder(&content).Encode(order); err != nil {
		return err
	}
	var numbers []int
	for _, file := range files {
		numbers = append(numbers, int(file.Fd()))
	}
	size := binary.LittleEndian.AppendUint32(nil, uint32(content.Len()))
	if err := unix.Sendmsg(int(socket.Fd()), size, unix.UnixRights(numbers...), nil, unix.MSG_NOSIGNAL); err != nil {
		return err
	}
	_, err := socket.Write(content.Bytes())
	return err
}

// readOrder waits for the next order, and returns it with the numbers of the program's open files.
func readOrder(socket *os.File) (Order, []int, error) {
	size, rights := make([]byte, sizeOfSize), make([]byte, unix.CmsgSpace(filesOfProgram*4))
	got, gotRights, _, _, err := unix.Recvmsg(int(socket.Fd()), size, rights, unix.MSG_CMSG_CLOEXEC|unix.MSG_WAITALL)
	if err != nil {
		return Order{}, nil, err
	}
	if got != len(size) {
		return Order{}, nil, io.EOF
	}
	controls, err := unix.ParseSocketControlMessage(rights[:gotRights])
	if err != nil {
		return Order{}, nil, err
	}
	if len(controls) != 1 {
		return Order{}, nil, errors.New("an order came without open files")
	}
	files, err := unix.ParseUnixRights(&controls[0])
	if err != nil {
		return Order{}, nil, err
	}
	var order Order
	err = gob.NewDecoder(io.LimitReader(socket, int64(binary.LittleEndian.Uint32(size)))).Decode(&order)
	return order, files, err
}

// serve does each order that comes, and returns an exit code when no more can come.
func serve(ownFile string, socket *os.File) int {
	if err := (Message{Kind: Started}).send(socket); err != nil {
		return exitFailed
	}
	for {
		order, files, err := readOrder(socket)
		if err != nil {
			return exitFailed
		}
		if err := order.do(ownFile, files).send(socket); err != nil {
			return exitFailed
		}
	}
}

// do runs the program with files as its open files, closes them, and returns the answer to the order.
func (order Order) do(ownFile string, files []int) Message {
	attributes := &syscall.ProcAttr{Dir: order.Folder, Env: order.Environment}
	for _, file := range files {
		attributes.Files = append(attributes.Files, uintptr(file))
	}
	process, err := startByOwnFile(ownFile, aloneArgument, order.Path, order.Arguments, attributes)
	for _, file := range files {
		unix.Close(file)
	}
	if err != nil {
		return notStarted(err)
	}
	return Message{Kind: Ended, Number: uint32(waitFor(process, io.Discard))}
}

// giveUpProcesses keeps what the calling goroutine becomes from starting a process.
// It also keeps it from having another process start one.
// It locks the goroutine to its thread for good.
func giveUpProcesses() error {
	const setFilter, allThreads = 1, 1 // SECCOMP_SET_MODE_FILTER, SECCOMP_FILTER_FLAG_TSYNC
	// Landlock limits one thread, which therefore must be the one that becomes the program.
	runtime.LockOSThread()
	// The kernel takes a filter or a limit only from a thread that has given up new privileges.
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return err
	}
	if err := closeOffOtherProcesses(); err != nil {
		return err
	}
	steps := filter.BytesWithoutProcesses()
	program := unix.SockFprog{Len: uint16(len(steps) / unix.SizeofSockFilter), Filter: (*unix.SockFilter)(unsafe.Pointer(&steps[0]))}
	thread, _, errno := unix.Syscall(unix.SYS_SECCOMP, setFilter, allThreads, uintptr(unsafe.Pointer(&program)))
	runtime.KeepAlive(steps)
	if errno != 0 {
		return errno
	}
	// The kernel answers with the number of a thread that could not take the filter, and then gives it to none.
	if thread != 0 {
		return unix.EBUSY
	}
	return nil
}

// closeOffOtherProcesses shuts the calling thread, and what it becomes, off from the processes that run now.
// Neither can attach to one of them, open its memory or see what its open files are.
// The thread must have given up new privileges.
// Nothing changes on a machine without Landlock.
func closeOffOtherProcesses() error {
	if _, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, 0, 0, unix.LANDLOCK_CREATE_RULESET_VERSION); errno != 0 {
		return nil
	}
	// Landlock refuses all this to any limited thread, but wants a right to limit: here that of making block devices.
	limits := unix.LandlockRulesetAttr{Access_fs: unix.LANDLOCK_ACCESS_FS_MAKE_BLOCK}
	rules, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, uintptr(unsafe.Pointer(&limits)), unsafe.Sizeof(limits), 0)
	if errno != 0 {
		return errno
	}
	defer unix.Close(int(rules))
	if _, _, errno := unix.Syscall(unix.SYS_LANDLOCK_RESTRICT_SELF, rules, 0, 0); errno != 0 {
		return errno
	}
	return nil
}
