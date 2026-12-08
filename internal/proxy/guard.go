// guard.go holds a trusted route's request guards, each pure:
// the method and path patterns a request must match, the body selectors that refuse a JSON body,
// and the check that collapses a request's path and refuses one that could leave the path it names.

package proxy

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
)

// allowPatternForm says how an allow pattern is written, for a refusal to show.
const allowPatternForm = "a pattern is a method, one space and a path opening with /, such as `GET /org/**`, " +
	"where `*` matches within one path segment and `**` across segments"

// bodySelectorForm says how a body selector is written, for a refusal to show.
const bodySelectorForm = "a selector is member names joined by `.`, each optionally followed by `[]` for every array element, " +
	"then optionally `=` and a value pattern in which `*` matches any characters, such as `tools[].type=web_fetch*`"

// maxJSONDepth bounds how deep a guarded body nests objects and arrays, since its decoding recurses once per level.
const maxJSONDepth = 10000

// methodPattern is what the method of an allow pattern must match.
var methodPattern = regexp.MustCompile(`^[A-Z]+$`)

// repeatedSlashes is a run of slashes that a request's path collapses to one.
var repeatedSlashes = regexp.MustCompile(`/{2,}`)

// allowPattern is a parsed allow pattern: the method a request must have, and the expression its path must match.
type allowPattern struct {
	method string
	path   *regexp.Regexp
}

// CheckAllowPattern refuses text unless it is a method of upper-case letters, one space and a path opening with `/`.
// The path holds no space, `?` or `#`; a `*` in it matches within one path segment and `**` across segments.
func CheckAllowPattern(text string) error {
	_, err := parseAllowPattern(text)
	return err
}

// parseAllowPattern answers the allow pattern text writes, refusing it as CheckAllowPattern does.
func parseAllowPattern(text string) (allowPattern, error) {
	method, path, _ := strings.Cut(text, " ")
	if !methodPattern.MatchString(method) || !strings.HasPrefix(path, "/") || strings.ContainsAny(path, " ?#") {
		return allowPattern{}, errors.New(allowPatternForm)
	}
	return allowPattern{method: method, path: globExpression(path, `[^/]*`, `.*`)}, nil
}

// matches reports whether a request of method to path, an escaped path, matches the pattern.
func (pattern allowPattern) matches(method, path string) bool {
	return method == pattern.method && pattern.path.MatchString(path)
}

// bodySelector is a parsed body selector: the member path it selects, and the pattern a selected value must match.
type bodySelector struct {
	// text is the selector as the grants file writes it, for a refusal to name.
	text  string
	steps []selectorStep
	// value matches a selected scalar, or is nil for a selector that matches whatever value it selects.
	value *regexp.Regexp
}

// selectorStep is one member of a selector's path.
type selectorStep struct {
	member string
	// arrays counts the `[]` after the member: the levels of arrays into whose every element the selector descends.
	arrays int
}

// CheckBodySelector refuses text unless it is member names joined by `.`, each optionally followed by one or more `[]`.
// The path may be followed by `=` and a value pattern, in which `*` matches any characters.
// A member name is not empty and holds no `[` or `]`.
func CheckBodySelector(text string) error {
	_, err := parseBodySelector(text)
	return err
}

// parseBodySelector answers the body selector text writes, refusing it as CheckBodySelector does.
func parseBodySelector(text string) (bodySelector, error) {
	path, value, hasValue := strings.Cut(text, "=")
	selector := bodySelector{text: text}
	for _, part := range strings.Split(path, ".") {
		step := selectorStep{member: part}
		for strings.HasSuffix(step.member, "[]") {
			step.member = strings.TrimSuffix(step.member, "[]")
			step.arrays++
		}
		if step.member == "" || strings.ContainsAny(step.member, "[]") {
			return bodySelector{}, errors.New(bodySelectorForm)
		}
		selector.steps = append(selector.steps, step)
	}
	if hasValue {
		selector.value = globExpression(value, `(?s:.*)`, `(?s:.*)`)
	}
	return selector, nil
}

// matches reports whether the selector selects a value of document, a decoded JSON document, that its pattern matches.
func (selector bodySelector) matches(document any) bool {
	return selector.matchesFrom(document, 0)
}

// matchesFrom reports whether the selector's steps from step on select a matching value of value.
func (selector bodySelector) matchesFrom(value any, step int) bool {
	if step == len(selector.steps) {
		return selector.matchesValue(value)
	}
	object, isObject := value.(map[string]any)
	if !isObject {
		return false
	}
	member, present := object[selector.steps[step].member]
	return present && selector.matchesElements(member, selector.steps[step].arrays, step+1)
}

// matchesElements reports whether, arrays levels of array down from value, an element matches from step next on.
func (selector bodySelector) matchesElements(value any, arrays, next int) bool {
	if arrays == 0 {
		return selector.matchesFrom(value, next)
	}
	elements, isArray := value.([]any)
	if !isArray {
		return false
	}
	for _, element := range elements {
		if selector.matchesElements(element, arrays-1, next) {
			return true
		}
	}
	return false
}

// matchesValue reports whether the selector's pattern matches value.
// A string matches by its content, and a number, boolean or null by its JSON text; an object or array never matches.
// A selector without a pattern matches every value.
func (selector bodySelector) matchesValue(value any) bool {
	if selector.value == nil {
		return true
	}
	switch scalar := value.(type) {
	case string:
		return selector.value.MatchString(scalar)
	case json.Number:
		return selector.value.MatchString(scalar.String())
	case bool:
		return selector.value.MatchString(strconv.FormatBool(scalar))
	case nil:
		return selector.value.MatchString("null")
	}
	return false
}

// globExpression answers an anchored expression matching glob:
// each `**` stands for doubleStar, each other `*` for star, and every other character for itself.
func globExpression(glob, star, doubleStar string) *regexp.Regexp {
	var expression strings.Builder
	expression.WriteString(`^`)
	for rest := glob; rest != ""; {
		switch {
		case strings.HasPrefix(rest, "**"):
			expression.WriteString(doubleStar)
			rest = rest[2:]
		case rest[0] == '*':
			expression.WriteString(star)
			rest = rest[1:]
		default:
			literal, _, _ := strings.Cut(rest, "*")
			expression.WriteString(regexp.QuoteMeta(literal))
			rest = rest[len(literal):]
		}
	}
	expression.WriteString(`$`)
	return regexp.MustCompile(expression.String())
}

// guardedPath answers rawPath, an origin-form request's escaped path, with each run of slashes collapsed to one.
// It refuses a path that does not open with `/`, an encoded slash or dot, a `.` or `..` segment, and a malformed escape.
// An upstream that decoded such a path could serve another path than the one the route's patterns matched.
func guardedPath(rawPath string) (string, error) {
	lower := strings.ToLower(rawPath)
	switch {
	case !strings.HasPrefix(rawPath, "/"):
		return "", fmt.Errorf("the path %q does not open with /", rawPath)
	case strings.Contains(lower, "%2f"):
		return "", fmt.Errorf("the path %s holds an encoded slash", rawPath)
	case strings.Contains(lower, "%2e"):
		return "", fmt.Errorf("the path %s holds an encoded dot", rawPath)
	}
	path := repeatedSlashes.ReplaceAllString(rawPath, "/")
	for _, segment := range strings.Split(path, "/") {
		if segment == "." || segment == ".." {
			return "", fmt.Errorf("the path %s holds a dot segment", rawPath)
		}
	}
	for i := 0; i < len(path); i++ {
		if path[i] == '%' && (i+2 >= len(path) || !isHexDigit(path[i+1]) || !isHexDigit(path[i+2])) {
			return "", fmt.Errorf("the path %s holds a malformed escape", rawPath)
		}
	}
	return path, nil
}

// isHexDigit reports whether character is a hexadecimal digit.
func isHexDigit(character byte) bool {
	return strings.IndexByte("0123456789abcdefABCDEF", character) >= 0
}

// decodeJSONDocument decodes data as one JSON value, keeping each number's text.
// It refuses data that is not JSON, holds more than one value, or names a member of one object twice.
// An upstream may keep another of a member's duplicates than the one a selector judged.
// It refuses data that nests objects and arrays deeper than maxJSONDepth levels, which would exhaust the stack.
func decodeJSONDocument(data []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	document, err := decodeJSONValue(decoder, 0)
	if err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("the body holds more than one JSON value")
	}
	return document, nil
}

// decodeJSONValue decodes the next JSON value from decoder, inside depth enclosing objects and arrays.
// It refuses an object that names a member twice, and an object or array past maxJSONDepth levels.
func decodeJSONValue(decoder *json.Decoder, depth int) (any, error) {
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	if (token == json.Delim('{') || token == json.Delim('[')) && depth >= maxJSONDepth {
		return nil, fmt.Errorf("the body nests deeper than %d levels", maxJSONDepth)
	}
	switch token {
	case json.Delim('{'):
		object := map[string]any{}
		for decoder.More() {
			key, err := decoder.Token()
			if err != nil {
				return nil, err
			}
			// Inside an object the decoder answers each member's name as a string.
			name := key.(string)
			if _, seen := object[name]; seen {
				return nil, fmt.Errorf("an object names the member %q twice", name)
			}
			if object[name], err = decodeJSONValue(decoder, depth+1); err != nil {
				return nil, err
			}
		}
		_, err := decoder.Token()
		return object, err
	case json.Delim('['):
		elements := []any{}
		for decoder.More() {
			element, err := decodeJSONValue(decoder, depth+1)
			if err != nil {
				return nil, err
			}
			elements = append(elements, element)
		}
		_, err := decoder.Token()
		return elements, err
	}
	return token, nil
}
