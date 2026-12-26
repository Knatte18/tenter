// filter_test.go runs the filter on single calls, as the kernel would.

package filter_test

import (
	"encoding/binary"
	"testing"

	"github.com/Knatte18/tenter/internal/filter"
)

const (
	allowed   = 0x7fff0000
	refused   = 0x00050001
	isMissing = 0x00050026
	killed    = 0x80000000
)

// judge returns the answer of the filter to a call with the given first two arguments.
func judge(t *testing.T, program []byte, processor, call uint32, arguments [2]uint64) uint32 {
	t.Helper()
	judged := make([]byte, 64)
	binary.LittleEndian.PutUint32(judged[0:], call)
	binary.LittleEndian.PutUint32(judged[4:], processor)
	binary.LittleEndian.PutUint64(judged[16:], arguments[0])
	binary.LittleEndian.PutUint64(judged[24:], arguments[1])
	var loaded uint32
	for at := 0; at < len(program); at += 8 {
		value := binary.LittleEndian.Uint32(program[at+4:])
		isTrue := false
		switch code := binary.LittleEndian.Uint16(program[at:]); code {
		case 0x20:
			loaded = binary.LittleEndian.Uint32(judged[value:])
			continue
		case 0x06:
			return value
		case 0x15:
			isTrue = loaded == value
		case 0x35:
			isTrue = loaded >= value
		case 0x45:
			isTrue = loaded&value != 0
		default:
			t.Fatalf("unknown instruction %#x", code)
		}
		if isTrue {
			at += 8 * int(program[at+2])
		} else {
			at += 8 * int(program[at+3])
		}
	}
	t.Fatal("the filter ended without an answer")
	return 0
}

func TestFilterRefusesWhatCanHarmTheTent(t *testing.T) {
	t.Parallel()
	const amd64, i386 = 0xc000003e, 0x40000003
	program, withoutProcesses := filter.Bytes(), filter.BytesWithoutProcesses()
	always := []uint32{
		103, 153, 155, 163, 164, 165, 166, 167, 168, 169, 172, 173, 175, 176, 179, 212, 227, 246, 248, 249, 250,
		298, 304, 308, 313, 320, 321, 323, 425, 426, 427, 428, 429, 430, 431, 432, 433, 442, 443,
	}
	for _, call := range always {
		for _, one := range [][]byte{program, withoutProcesses} {
			if answer := judge(t, one, amd64, call, [2]uint64{}); answer != refused {
				t.Errorf("call %d gets %#x; want %#x", call, answer, refused)
			}
		}
	}

	tests := []struct {
		name      string
		processor uint32
		call      uint32
		arguments [2]uint64
		want      uint32
	}{
		{"read", amd64, 0, [2]uint64{}, allowed},
		{"the last call before x32", amd64, 0x3fffffff, [2]uint64{}, allowed},
		{"x32", amd64, 0x40000000, [2]uint64{}, refused},
		{"i386", i386, 20, [2]uint64{}, killed},
		{"clone3", amd64, 435, [2]uint64{}, isMissing},
		{"clone for a thread", amd64, 56, [2]uint64{0x3d0f00}, allowed},
		{"clone with a user namespace", amd64, 56, [2]uint64{0x10000011}, refused},
		{"clone with a mount namespace", amd64, 56, [2]uint64{0x00020011}, refused},
		{"unshare of open files", amd64, 272, [2]uint64{0x400}, allowed},
		{"unshare with a time namespace", amd64, 272, [2]uint64{0x80}, refused},
		{"unshare with a network namespace", amd64, 272, [2]uint64{0x40000000}, refused},
		{"ioctl for the size of a terminal", amd64, 16, [2]uint64{0, 0x5413}, allowed},
		{"ioctl TIOCSTI", amd64, 16, [2]uint64{0, 0x5412}, refused},
		{"ioctl TIOCSTI with a high half", amd64, 16, [2]uint64{0, 0x100005412}, refused},
		{"ioctl TIOCLINUX", amd64, 16, [2]uint64{0, 0x541c}, refused},
		{"socket with a file", amd64, 41, [2]uint64{1}, allowed},
		{"socket for IPv4", amd64, 41, [2]uint64{2}, allowed},
		{"socket for IPv6", amd64, 41, [2]uint64{10}, allowed},
		{"socket to the kernel", amd64, 41, [2]uint64{16}, allowed},
		{"socket for encryption", amd64, 41, [2]uint64{38}, refused},
		{"socket to a virtual machine", amd64, 41, [2]uint64{40}, refused},
		{"personality as a question", amd64, 135, [2]uint64{0xffffffff}, allowed},
		{"personality of the ordinary kind", amd64, 135, [2]uint64{0}, allowed},
		{"personality with a new value", amd64, 135, [2]uint64{0x0040000}, refused},
	}
	for _, tt := range tests {
		if answer := judge(t, program, tt.processor, tt.call, tt.arguments); answer != tt.want {
			t.Errorf("%s gets %#x; want %#x", tt.name, answer, tt.want)
		}
		if answer := judge(t, withoutProcesses, tt.processor, tt.call, tt.arguments); answer != tt.want {
			t.Errorf("without processes, %s gets %#x; want %#x", tt.name, answer, tt.want)
		}
	}

	const newProcess = 0x01200011
	making := []struct {
		name  string
		call  uint32
		flags uint64
	}{
		{"fork", 57, 0},
		{"vfork", 58, 0},
		{"clone for a process", 56, newProcess},
	}
	for _, tt := range making {
		arguments := [2]uint64{tt.flags}
		if answer := judge(t, program, amd64, tt.call, arguments); answer != allowed {
			t.Errorf("%s gets %#x; want %#x", tt.name, answer, allowed)
		}
		if answer := judge(t, withoutProcesses, amd64, tt.call, arguments); answer != refused {
			t.Errorf("without processes, %s gets %#x; want %#x", tt.name, answer, refused)
		}
	}
}
