// Package escape keeps text from files and paths from controlling the terminal it is printed in.
package escape

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Text returns text with every byte that is not part of an ordinary character written as \x and two digits.
// A backslash is doubled, so that no text can look like an escape.
func Text(text string) string {
	var escaped strings.Builder
	for len(text) > 0 {
		character, size := utf8.DecodeRuneInString(text)
		switch {
		case character == '\\':
			escaped.WriteString(`\\`)
		case unicode.IsPrint(character) && !(character == utf8.RuneError && size == 1):
			escaped.WriteString(text[:size])
		default:
			for _, b := range []byte(text[:size]) {
				fmt.Fprintf(&escaped, `\x%02x`, b)
			}
		}
		text = text[size:]
	}
	return escaped.String()
}
