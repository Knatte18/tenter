// sockets_test.go checks the hand-written reader of the kernel's list against the regular expression it replaced.
// The regular expression stays here as the reference answer, and the file times the two over a busy machine's list.

package sockets

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// referenceStart is the regular expression the reader replaced: it matches what stands before the path in an entry.
var referenceStart = regexp.MustCompile(`(?m)^[0-9a-f]+: [0-9A-F]{8} [0-9A-F]{8} [0-9A-F]{8} [0-9A-F]{4} [0-9A-F]{2} +[0-9]+(?: |$)`)

// boundPathsReference returns the full paths of content the way the regular expression did, as the reference answer.
func boundPathsReference(content string) []string {
	var paths []string
	starts := referenceStart.FindAllStringIndex(content, -1)
	for i, start := range starts {
		end := len(content)
		if i+1 < len(starts) {
			end = starts[i+1][0]
		}
		if path := strings.TrimSuffix(content[start[1]:end], "\n"); strings.HasPrefix(path, "/") {
			paths = append(paths, path)
		}
	}
	slices.Sort(paths)
	return slices.Compact(paths)
}

const header = "Num       RefCount Protocol Flags    Type St Inode Path\n"

func TestBoundPathsReturnsEachFullPathOnce(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		content string
		want    []string
		// joined holds the paths that are there when an entry is part of the path before it.
		joined []string
	}{
		{
			"a named socket is found, an unnamed one is not",
			header +
				"0000000000000000: 00000002 00000000 00010000 0001 01 12345 /run/foo.sock\n" +
				"0000000000000000: 00000003 00000000 00000000 0001 03 23456\n" +
				"0000000000000000: 00000002 00000000 00010000 0001 01 34567 /tmp/bar\n",
			[]string{"/run/foo.sock", "/tmp/bar"},
			[]string{"/run/foo.sock\n0000000000000000: 00000003 00000000 00000000 0001 03 23456"},
		},
		{
			"the same path twice is returned once",
			header +
				"0000000000000000: 00000002 00000000 00010000 0001 01 11111 /run/dup\n" +
				"0000000000000000: 00000002 00000000 00010000 0001 01 22222 /run/dup\n",
			[]string{"/run/dup"},
			[]string{"/run/dup\n0000000000000000: 00000002 00000000 00010000 0001 01 22222 /run/dup"},
		},
		{
			"a relative path is left out",
			header +
				"0000000000000000: 00000002 00000000 00010000 0001 01 33333 relative/name\n" +
				"0000000000000000: 00000002 00000000 00010000 0001 01 44444 /abs/name\n",
			[]string{"/abs/name"},
			nil,
		},
		{
			"a folder has the name of an entry",
			header +
				"0000000000000000: 00000002 00000000 00010000 0001 01 55555 /p/a\n0: 00000000 00000000 00000000 0000 00 1 /s\n",
			[]string{"/p/a", "/s"},
			[]string{"/p/a\n0: 00000000 00000000 00000000 0000 00 1 /s"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := boundPaths(tt.content); !slices.Equal(got, tt.want) {
				t.Errorf("boundPaths = %q; want %q", got, tt.want)
			}
			if got := boundPathsReference(tt.content); !slices.Equal(got, tt.want) {
				t.Errorf("the reference returned %q; want %q", got, tt.want)
			}
			if got := joinedPaths(tt.content); !slices.Equal(got, tt.joined) {
				t.Errorf("joinedPaths = %q; want %q", got, tt.joined)
			}
		})
	}
}

func TestBoundPathsMatchesTheReferenceOverEveryShape(t *testing.T) {
	t.Parallel()
	entry := "0000000000000000: 00000002 00000000 00010000 0001 01 "
	tests := []struct {
		name    string
		content string
	}{
		{"empty", ""},
		{"only the header", header},
		{"ordinary entries", header + entry + "12345 /run/a\n" + entry + "67890 /run/b\n"},
		{"an unnamed socket ends its line", header + entry + "12345\n" + entry + "67890 /run/b\n"},
		{"a path over several lines holds a plain line", header + entry + "12345 /weird\nnot an entry here\n" + entry + "67890 /run/b\n"},
		{"a path holds a line that looks like an entry", header + entry + "12345 /first\n" + entry + "67890 /second\n"},
		{"a field in lowercase hex is no entry", header + entry + "12345 /real\n" + "0000000000000000: 0000000a 00000000 00010000 0001 01 55555 /trap\n"},
		{"nine hex digits in a field is no entry", header + entry + "12345 /real\n" + "0000000000000000: 000000021 00000000 00010000 0001 01 55555 /nine\n"},
		{"a colon and hex on the path's own line stay in the path", header + entry + "12345 /path with 0000: 00000002 in it\n"},
		{"the list is cut off with no trailing newline", header + entry + "12345 /run/cut"},
		{"the last entry is cut off before its inode", header + entry + "12345 /run/ok\n0000000000000000: 00000002 0000"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got, want := boundPaths(tt.content), boundPathsReference(tt.content); !slices.Equal(got, want) {
				t.Errorf("boundPaths = %q; the reference = %q", got, want)
			}
		})
	}
}

// listOf returns a kernel list of count entries, one in seven of them unnamed, as a busy machine's would look.
func listOf(count int) string {
	var list strings.Builder
	list.WriteString(header)
	for i := range count {
		fmt.Fprintf(&list, "0000000000000000: 00000002 00000000 00010000 0001 01 %d", 100000+i)
		if i%7 != 0 {
			fmt.Fprintf(&list, " /run/user/1000/app-%d/socket", i)
		}
		list.WriteByte('\n')
	}
	return list.String()
}

func BenchmarkBoundPaths(b *testing.B) {
	content := listOf(1500)
	b.Run("reference", func(b *testing.B) {
		for b.Loop() {
			boundPathsReference(content)
		}
	})
	b.Run("reader", func(b *testing.B) {
		for b.Loop() {
			boundPaths(content)
		}
	})
}
