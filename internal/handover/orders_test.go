// orders_test.go tests the form of an order, which the tests of the Rust program give too, and that of its answer.

package handover_test

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/tenter/internal/handover"
	"github.com/Knatte18/tenter/internal/place"
)

func TestOrderIsSentInTheAgreedFormWithItsFiles(t *testing.T) {
	t.Parallel()
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	ours, theirs := os.NewFile(uintptr(pair[0]), "ours"), os.NewFile(uintptr(pair[1]), "theirs")
	defer ours.Close()
	defer theirs.Close()
	var files handover.OrderFiles
	for i := range files {
		file, err := os.Create(filepath.Join(t.TempDir(), "file"))
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		files[i] = file
	}

	order := handover.Order{
		Path:        "/usr/bin/sh",
		Arguments:   []string{"sh", "-c", `read -r line; echo "$line $VALUE $PWD"; echo err >&2; exit 7`},
		Environment: []place.Variable{{Name: "VALUE", Value: "a\xff"}},
		Folder:      "/usr",
	}
	if err := order.Send(ours, files); err != nil {
		t.Fatal(err)
	}
	line, beside := make([]byte, 4096), make([]byte, 256)
	count, besideCount, _, _, err := unix.Recvmsg(pair[1], line, beside, unix.MSG_CMSG_CLOEXEC)
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join("testdata", "order.json"))
	if err != nil {
		t.Fatal(err)
	}
	if got := string(line[:count]); got != string(want) {
		t.Errorf("Send wrote %s; want %s", got, want)
	}
	messages, err := unix.ParseSocketControlMessage(beside[:besideCount])
	if err != nil || len(messages) != 1 {
		t.Fatalf("Send put %d messages beside the order, %v; want 1", len(messages), err)
	}
	numbers, err := unix.ParseUnixRights(&messages[0])
	if err != nil || len(numbers) != len(files) {
		t.Fatalf("Send sent the files %v, %v; want %d", numbers, err, len(files))
	}
	for i, number := range numbers {
		got := os.NewFile(uintptr(number), "sent")
		defer got.Close()
		sent, err := got.Stat()
		if err != nil {
			t.Fatal(err)
		}
		if given, err := files[i].Stat(); err != nil || !os.SameFile(sent, given) {
			t.Errorf("file %d of the order is not the one given: %v", i, err)
		}
	}
}

func TestAnswerIsReadInTheAgreedForm(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, line string
		want       handover.Answer
		// isRefused is true when the line does not have the form.
		isRefused bool
	}{
		{name: "ended", line: `{"exit_code":7,"error_number":null}` + "\n", want: handover.Answer{Code: 7}},
		{name: "never ran", line: `{"exit_code":null,"error_number":2}` + "\n", want: handover.Answer{NotStarted: syscall.ENOENT}},
		{name: "both", line: `{"exit_code":7,"error_number":2}` + "\n", isRefused: true},
		{name: "neither", line: `{"exit_code":null,"error_number":null}` + "\n", isRefused: true},
		{name: "missing field", line: `{"exit_code":7}` + "\n", isRefused: true},
		{name: "unknown field", line: `{"exit_code":7,"error_number":null,"new":1}` + "\n", isRefused: true},
		{name: "double field", line: `{"exit_code":1,"exit_code":7,"error_number":null}` + "\n", isRefused: true},
		{name: "cut off", line: `{"exit_code":7,"error_number":null}`, isRefused: true},
	}
	for _, tt := range tests {
		got, err := handover.ReadAnswer(strings.NewReader(tt.line))
		if got != tt.want || (err != nil) != tt.isRefused {
			t.Errorf("%s: ReadAnswer = %+v, %v; want %+v and refused %t", tt.name, got, err, tt.want, tt.isRefused)
		}
	}
	if _, err := handover.ReadAnswer(strings.NewReader("")); err != io.EOF {
		t.Errorf("ReadAnswer of a socket that ended = %v; want %v", err, io.EOF)
	}
}
