// Package login reads the files that programs keep their real logins in, and has them renewed before their keys expire.
// It gives the texts that a login needs and the end of its key, and no error of its own holds any part of a file.
// The Rust program renews a file, in a process of its own that lives on when a camp daemon ends.
package login

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/Knatte18/tenter/internal/safepath"
)

// maxFileSize is the most bytes that a login file can hold.
const maxFileSize = 1 << 20

// ErrMissing means that there is no login file.
var ErrMissing = errors.New("the login file is missing")

// The reasons why a login file that is there cannot be used.
var (
	errNotOrdinary = errors.New("the login file is not an ordinary file")
	errTooLarge    = errors.New("the login file holds more than 1 MiB")
	errNotJSON     = errors.New("the login file does not hold a whole JSON object")
)

// dateForm is the form of a date with a time zone as RFC 3339 has it, whatever day and time it names.
var dateForm = regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d+)?(Z|[+-]([01]\d|2[0-3]):[0-5]\d)$`)

// File is what a login file held when it was read.
type File struct {
	fields map[string]any
}

// Read returns what the login file at path holds now. The path must be looked up, and no link in it is followed.
// It waits up to a second for a file that is being written, or until ctx is done.
// The error is ErrMissing when there is no such file.
func Read(ctx context.Context, path string) (File, error) {
	const patience, pause = time.Second, 20 * time.Millisecond
	for deadline := time.Now().Add(patience); ; {
		content, err := readOrdinaryFile(path)
		if err != nil {
			return File{}, err
		}
		var read File
		// The error of the parser can hold a part of the file. A null is no error, and leaves the fields nil.
		if json.Unmarshal(content, &read.fields) == nil && read.fields != nil {
			return read, nil
		}
		if !time.Now().Before(deadline) {
			return File{}, errNotJSON
		}
		select {
		case <-ctx.Done():
			return File{}, ctx.Err()
		case <-time.After(pause):
		}
	}
}

// readOrdinaryFile returns the content of the ordinary file at path.
func readOrdinaryFile(path string) ([]byte, error) {
	opened, err := safepath.OpenToRead(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrMissing
	} else if err != nil {
		return nil, err
	}
	defer opened.Close()
	info, err := opened.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errNotOrdinary
	}
	content, err := io.ReadAll(io.LimitReader(opened, maxFileSize+1))
	if err == nil && len(content) > maxFileSize {
		return nil, errTooLarge
	}
	return content, err
}

// Key returns the text that field leads to, with one name for each level.
// It reports false when there is none, or when it is anything but one word of visible ASCII signs.
func (file File) Key(field []string) (string, bool) {
	text, isUsable := file.Text(field)
	return text, isUsable && !strings.Contains(text, " ")
}

// Text returns the text that field leads to, with one name for each level.
// It reports false when there is none, or when it is empty or holds anything but visible ASCII signs and spaces.
func (file File) Text(field []string) (string, bool) {
	text, _ := file.at(field).(string)
	isUnusable := func(sign rune) bool { return sign < ' ' || sign > '~' }
	return text, text != "" && !strings.ContainsFunc(text, isUnusable)
}

// End returns the end of a key that field leads to, with one name for each level.
// It is given as seconds or milliseconds since 1970, as a date with a time zone, or as a JWT that holds its own end.
// End reports false for anything else.
func (file File) End(field []string) (time.Time, bool) {
	switch found := file.at(field).(type) {
	case float64:
		return endFromNumber(found)
	case string:
		// time.Parse would also take an hour of one digit, a comma before the fraction and a zone of a day or more.
		if dateForm.MatchString(found) {
			end, err := time.Parse(time.RFC3339, found)
			return end, err == nil
		}
		return endOfJWT(found)
	}
	return time.Time{}, false
}

// at returns what field leads to in the file, and nil when it leads nowhere.
func (file File) at(field []string) any {
	var found any = file.fields
	for _, name := range field {
		// A level that is no map has no names, and gives nil.
		level, _ := found.(map[string]any)
		found = level[name]
	}
	return found
}

// endFromNumber returns the time that lies count seconds or milliseconds after the start of 1970.
// It reports false for a number that is neither.
func endFromNumber(count float64) (time.Time, bool) {
	// As seconds, the first bound is the year 5138, and as milliseconds it is 1973.
	const leastMilliseconds, tooLarge = 1e11, 1e15
	switch {
	case !(count > 0 && count < tooLarge):
		return time.Time{}, false
	case count >= leastMilliseconds:
		return time.UnixMilli(int64(count)), true
	}
	return time.Unix(int64(count), 0), true
}

// endOfJWT returns the end that a JWT names in its own exp, and false for a text that is no JWT or names none.
func endOfJWT(text string) (time.Time, bool) {
	const partsOfJWT = 3
	parts := strings.Split(text, ".")
	if len(parts) != partsOfJWT {
		return time.Time{}, false
	}
	content, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return time.Time{}, false
	}
	var claims map[string]any
	if json.Unmarshal(content, &claims) != nil {
		return time.Time{}, false
	}
	end, _ := claims["exp"].(float64)
	return endFromNumber(end)
}

// TurnOffCoreDumps keeps the kernel from writing the memory of this process anywhere when it crashes.
func TurnOffCoreDumps() error {
	if err := syscall.Setrlimit(syscall.RLIMIT_CORE, &syscall.Rlimit{}); err != nil {
		return err
	}
	// The limit does not hold where the kernel gives core dumps to a program, such as systemd-coredump.
	if _, _, errno := syscall.RawSyscall(syscall.SYS_PRCTL, syscall.PR_SET_DUMPABLE, 0, 0); errno != 0 {
		return errno
	}
	return nil
}
