// orders.go gives orders to a tent of the Rust program that takes them, and reads its answers.

package handover

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/tenter/internal/place"
)

// Order is a program to run in a tent that takes orders. Its paths are full and clean.
type Order struct {
	Path string
	// Arguments begin with the name of the program.
	Arguments []string
	// Environment holds every variable, also PATH.
	Environment []place.Variable
	// Folder is where the program starts.
	Folder string
}

// OrderFiles are the input, the output and the errors of the program, in this order.
type OrderFiles [3]*os.File

// orderForm is an Order as it is written.
type orderForm struct {
	Path        raw            `json:"path"`
	Arguments   []raw          `json:"arguments"`
	Environment []variableForm `json:"environment"`
	Folder      raw            `json:"folder"`
}

// Send gives the order at the other end of the tent's socket, and the files to its program.
// The tent must have answered the order before. The caller still has to close files.
func (order Order) Send(socket *os.File, files OrderFiles) error {
	line, err := json.Marshal(orderForm{raw(order.Path), raws(order.Arguments), each(order.Environment, formOfVariable),
		raw(order.Folder)})
	if err != nil {
		return err
	}
	line = append(line, '\n')
	var numbers []int
	for _, file := range files {
		numbers = append(numbers, int(file.Fd()))
	}
	sent, err := unix.SendmsgN(int(socket.Fd()), line, unix.UnixRights(numbers...), nil, unix.MSG_NOSIGNAL)
	if err != nil {
		return err
	}
	_, err = socket.Write(line[sent:])
	return err
}

// Answer is what came of an order.
type Answer struct {
	// Code is the exit code of the program, or 128 and the number of the signal that ended it.
	Code int
	// NotStarted is why the program never ran, and nil when it did.
	NotStarted error
}

// answerForm is an answer as it is written. Exactly one of the two is there.
type answerForm struct {
	ExitCode    *uint8 `json:"exit_code"`
	ErrorNumber *int32 `json:"error_number"`
}

// ReadAnswer waits for the answer to the order that was sent last. It gives an error when the tent ends without one.
func ReadAnswer(socket io.Reader) (Answer, error) {
	// Nothing follows an answer until the next order is given, so nothing more can be read here.
	line, err := bufio.NewReader(socket).ReadBytes('\n')
	if err != nil {
		return Answer{}, err
	}
	line = bytes.TrimSuffix(line, []byte("\n"))
	var written answerForm
	if err := json.Unmarshal(line, &written); err != nil {
		return Answer{}, fmt.Errorf("the answer to an order cannot be read: %w", err)
	}
	// The form has one way to be written, so a field that is unknown, missing or there twice shows here.
	again, err := json.Marshal(written)
	if err != nil {
		return Answer{}, err
	}
	if !bytes.Equal(line, again) || (written.ExitCode == nil) == (written.ErrorNumber == nil) {
		return Answer{}, errors.New("the answer to an order has a wrong form")
	}
	if written.ErrorNumber != nil {
		return Answer{NotStarted: syscall.Errno(*written.ErrorNumber)}, nil
	}
	return Answer{Code: int(*written.ExitCode)}, nil
}
