// yaml.go reads YAML into nodes that keep their line numbers.
// It refuses the parts of YAML that a policy does not use.

package policy

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"reflect"
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// The words that are filled in only in the content of ready-made files.
const (
	// FalseKeyWord stands for the false key of the tent.
	FalseKeyWord = "${false-key}"
	// ViaStart is followed by the name of a variable and a }, and stands for the address that the variable gets.
	ViaStart = "${via:"
)

// parserLine finds the line number in an error text of the YAML parser.
var parserLine = regexp.MustCompile(`^yaml: line (\d+): `)

// The kinds of error that the YAML parser keeps, as numbered in its version that is in use.
const (
	// noKind is what an alias to an unknown anchor leaves.
	noKind     = 0
	readerKind = 2
	parserKind = 4
)

// reader makes typed lines of one file.
type reader struct {
	file   string
	inPack bool
}

// pair is a key and its value.
type pair struct {
	key, value *yaml.Node
}

// at returns the position of node.
func (r reader) at(node *yaml.Node) Position {
	return Position{File: r.file, Line: node.Line}
}

// refuse returns an error that names the line of node.
func (r reader) refuse(node *yaml.Node, format string, arguments ...any) error {
	return r.at(node).Refuse(fmt.Sprintf(format, arguments...))
}

// pairs returns the keys and values of the only document in content, and none when content is empty.
func (r reader) pairs(content []byte) ([]pair, error) {
	decoder := yaml.NewDecoder(bytes.NewReader(content))
	document := yaml.Node{}
	if err := decoder.Decode(&document); errors.Is(err, io.EOF) {
		return nil, nil
	} else if err != nil {
		return nil, r.parserError(decoder, content, err)
	}
	second := yaml.Node{}
	if err := decoder.Decode(&second); err == nil {
		return nil, r.refuse(&second, "a second document starts here, and the file can hold only one")
	} else if !errors.Is(err, io.EOF) {
		return nil, r.parserError(decoder, content, err)
	}

	root := document.Content[0]
	if err := r.checkForm(root); err != nil {
		return nil, err
	}
	if root.Kind != yaml.MappingNode {
		return nil, r.refuse(root, "the file must hold lines such as read: [/usr/share/dict]")
	}
	return pairsOf(root), nil
}

// parserError returns the error that decoder found in content, with the file and the line.
func (r reader) parserError(decoder *yaml.Decoder, content []byte, err error) error {
	text := err.Error()
	line := 1
	if match := parserLine.FindStringSubmatch(text); match != nil {
		if number, err := strconv.Atoi(match[1]); err == nil {
			line = number
			text = text[len(match[0]):]
		}
	}
	if marked, found := findMarkedLine(decoder, content); found {
		line = marked
	}
	// The end of the file counts as a line of its own in the parser.
	lastLine := bytes.Count(bytes.TrimRight(content, "\n"), []byte("\n")) + 1
	position := Position{File: r.file, Line: min(line, lastLine)}
	return position.Refuse("not valid YAML: " + strings.TrimPrefix(text, "yaml: "))
}

// findMarkedLine returns the line of the error that decoder stopped at in content.
// It reports false for an error whose text already names that line.
func findMarkedLine(decoder *yaml.Decoder, content []byte) (int, bool) {
	// The YAML package keeps these marks to itself, and its error text names no line,
	// or the line where the surrounding list or map starts.
	state := reflect.ValueOf(decoder).Elem().FieldByName("parser").Elem()
	parser := state.FieldByName("parser")
	switch parser.FieldByName("error").Int() {
	case noKind:
		return int(state.FieldByName("event").FieldByName("start_mark").FieldByName("line").Int()) + 1, true
	case readerKind:
		offset := parser.FieldByName("problem_offset").Int()
		return bytes.Count(content[:offset], []byte("\n")) + 1, true
	case parserKind:
		return int(parser.FieldByName("problem_mark").FieldByName("line").Int()) + 1, true
	}
	return 0, false
}

// pairsOf returns the keys and values of a mapping.
func pairsOf(mapping *yaml.Node) []pair {
	pairs := make([]pair, 0, len(mapping.Content)/2)
	for i := 0; i < len(mapping.Content); i += 2 {
		pairs = append(pairs, pair{key: mapping.Content[i], value: mapping.Content[i+1]})
	}
	return pairs
}

// checkForm refuses what no line can hold, in node and everything below it.
func (r reader) checkForm(node *yaml.Node) error {
	switch {
	case node.Kind == yaml.AliasNode:
		return r.refuse(node, "an alias, *%s, is not allowed; a name that starts with * needs quotes", node.Value)
	case node.Anchor != "":
		return r.refuse(node, "an anchor, &%s, is not allowed", node.Anchor)
	case node.Style&yaml.TaggedStyle != 0:
		return r.refuse(node, "a tag, %s, is not allowed", node.Tag)
	case strings.Contains(node.Value, "\x00"):
		return r.refuse(node, "a zero byte is not allowed")
	}
	for _, word := range []string{FalseKeyWord, ViaStart} {
		if strings.Contains(node.Value, word) {
			return r.refuse(node, "%s works only inside a file that a line under files puts in the tent", word)
		}
	}
	if node.Kind == yaml.MappingNode {
		firstLine := map[string]int{}
		for _, pair := range pairsOf(node) {
			if pair.key.Kind != yaml.ScalarNode {
				continue
			}
			if line, given := firstLine[pair.key.Value]; given {
				return r.refuse(pair.key, "%s is given twice, first on line %d", pair.key.Value, line)
			}
			firstLine[pair.key.Value] = pair.key.Line
		}
	}
	for _, child := range node.Content {
		if err := r.checkForm(child); err != nil {
			return err
		}
	}
	return nil
}

// entries returns the texts listed under key.
func (r reader) entries(key string, value *yaml.Node) ([]*yaml.Node, error) {
	if value.Kind != yaml.SequenceNode {
		return nil, r.refuse(value, "%s takes a list, such as %s: [a, b]", key, key)
	}
	for _, entry := range value.Content {
		if err := r.checkText(key, entry); err != nil {
			return nil, err
		}
	}
	return value.Content, nil
}

// checkText refuses a node under key that is not a text.
func (r reader) checkText(key string, node *yaml.Node) error {
	if node.Kind != yaml.ScalarNode {
		return r.refuse(node, "%s takes a text here, not a list or a map", key)
	}
	if node.ShortTag() == "!!null" {
		if node.Value == "~" {
			return r.refuse(node, `a ~ alone means nothing in YAML: write "~" in quotes for your home folder`)
		}
		return r.refuse(node, "%s has an empty value", key)
	}
	return nil
}
