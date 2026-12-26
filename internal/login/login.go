// Package login reads the files that programs keep their real logins in.
// It gives the texts that a login needs, and no error of its own holds any part of a file.
package login

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"strings"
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
		// The error of the parser can hold a part of the file.
		if json.Unmarshal(content, &read.fields) == nil {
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
	var found any = file.fields
	for _, name := range field {
		// A level that is no map has no names, and gives nil.
		level, _ := found.(map[string]any)
		found = level[name]
	}
	text, _ := found.(string)
	isUnusable := func(sign rune) bool { return sign < ' ' || sign > '~' }
	return text, text != "" && !strings.ContainsFunc(text, isUnusable)
}
