// entries.go reads the addresses with rules: which requests each lets through, and which login goes with them.

package policy

import (
	"net/textproto"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Entry is an address with rules, which hold for that address and port alone, and not for the names below it.
type Entry struct {
	Address
	// Variable gets the address that programs in the tent send their requests to. It is empty for an entry with Trust.
	Variable string
	// Trust is the variable that gets the path of the certificates that programs in the tent trust.
	// It is empty for an entry with Variable. An entry with Trust has a Login.
	Trust string
	// Allow holds the only requests that are let through. There is at least one.
	Allow []Request
	// Login is nil when no login is put in.
	Login *Login
}

// Request is a kind of request that is let through.
type Request struct {
	Method string
	// Path begins with a slash. A part of it that is * stands for any one part that is not empty.
	Path string
}

// Login says which file holds a login, and where the login goes in a request.
type Login struct {
	File PathLine
	// Key leads to the key in the file, one name for each level.
	Key []string
	// Header gets the key, and is written as in "X-Api-Key".
	Header string
	Adds   []AddedHeader
	// Expires leads to the end of the key in the file, one name for each level. It is nil when the login names none.
	Expires []string
	// Renew is the command that renews the file, one text for each word, and nil when the login names none.
	// It begins with the name of a program or its full path. A login with Renew has Expires.
	Renew []string
}

// AddedHeader is a header that gets a text from the login file.
type AddedHeader struct {
	// Name is written as in "X-Api-Key".
	Name string
	// Field leads to the text in the file, one name for each level.
	Field []string
}

// defaultKeyHeader is the header that gets the key when the login names none.
const defaultKeyHeader = "Authorization"

var (
	methodForm = regexp.MustCompile(`^[A-Z]+(-[A-Z]+)*$`)
	// requestPathForm takes the signs that a path is sent with as they are, and a * only as a whole part.
	requestPathForm = regexp.MustCompile(`^(/([A-Za-z0-9._~!$&'()+,;=:@-]*|\*))+$`)
	headerNameForm  = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9_-]*[A-Za-z0-9])?$`)
)

// refusedMethods holds the methods that no line lets through.
// The first opens a connection that nobody can judge, and the second sends the real key back.
var refusedMethods = []string{"CONNECT", "TRACE"}

// messageHeaders holds the headers that say where a message goes, and where it ends.
var messageHeaders = []string{
	"Connection", "Content-Length", "Expect", "Host", "Keep-Alive", "Proxy-Connection", "Te", "Trailer",
	"Transfer-Encoding", "Upgrade",
}

// entry returns the address with rules that a map under network holds.
func (r reader) entry(node *yaml.Node) (Entry, error) {
	read := Entry{}
	given := map[string]*yaml.Node{}
	for _, pair := range pairsOf(node) {
		var err error
		switch pair.key.Value {
		case "address":
			if err = r.checkText("address", pair.value); err == nil {
				read.Address, err = r.address(pair.value)
			}
		case "via":
			read.Variable, err = r.entryVariable("via", pair.value)
		case "trust":
			read.Trust, err = r.entryVariable("trust", pair.value)
		case "allow":
			read.Allow, err = r.requests(pair.value)
		case "login":
			read.Login, err = r.login(pair.value)
		default:
			err = r.refuse(pair.key, "unknown key %s in an address with rules", pair.key.Value)
		}
		if err != nil {
			return Entry{}, err
		}
		given[pair.key.Value] = pair.key
	}
	if given["address"] == nil {
		return Entry{}, r.refuse(node, "an address with rules needs an address line, such as address: api.example.com")
	}
	return read, r.checkTogether(node, read.Host, given)
}

// checkTogether refuses an entry for host in node that lacks a line, or has two that cannot stand together.
// given holds the key of each line that the entry has.
func (r reader) checkTogether(node *yaml.Node, host string, given map[string]*yaml.Node) error {
	via, trust, allow, login := given["via"], given["trust"], given["allow"], given["login"]
	switch {
	case via != nil && trust != nil:
		return r.refuse(trust, "trust and via cannot stand together: choose the one that the program can use")
	case trust != nil && login == nil:
		return r.refuse(trust, "trust needs login beside it")
	case login != nil && (allow == nil || via == nil && trust == nil):
		return r.refuse(login, "login needs allow beside it, and one of via and trust")
	case allow != nil && via == nil && trust == nil:
		return r.refuse(allow, "allow needs via beside it, or trust and login")
	case allow == nil && via != nil:
		return r.refuse(via, "via needs allow beside it, with the requests to let through")
	case allow == nil:
		return r.refuse(node, "an address without rules is written alone, as in network: [%s]", host)
	}
	return nil
}

// entryVariable returns the variable that node names under key.
func (r reader) entryVariable(key string, node *yaml.Node) (string, error) {
	if err := r.checkText(key, node); err != nil {
		return "", err
	}
	switch {
	case !variableNameForm.MatchString(node.Value):
		return "", r.refuse(node, "%s cannot be the name of a variable", node.Value)
	case slices.Contains(ownVariables, node.Value):
		return "", r.refuse(node, "tenter sets %s itself", node.Value)
	}
	return node.Value, nil
}

// requests returns the requests listed under allow.
func (r reader) requests(value *yaml.Node) ([]Request, error) {
	entries, err := r.entries("allow", value)
	if err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return nil, r.refuse(value, "allow lists no request, so nothing would be let through")
	}
	requests := make([]Request, 0, len(entries))
	for _, entry := range entries {
		method, path, _ := strings.Cut(entry.Value, " ")
		switch {
		case slices.Contains(refusedMethods, strings.ToUpper(method)):
			return nil, r.refuse(entry, "%s is never let through", method)
		case !methodForm.MatchString(method):
			return nil, r.refuse(entry, "%s must begin with a method in capital letters, as in POST /v1/run", entry.Value)
		case !requestPathForm.MatchString(path):
			return nil, r.refuse(entry, "%s must have a path after one space, as in GET /v1/items/*/content: "+
				"a * stands for one whole part, and none of %%, ?, # and \\ can stand there", entry.Value)
		case strings.Contains(path, "//") || HasAmbiguousPart(path):
			return nil, r.refuse(entry, "%s has a //, or a part that is . or .., or that has ., .. or nothing before a ;, "+
				"and a request with such a path is never let through", entry.Value)
		}
		requests = append(requests, Request{Method: method, Path: path})
	}
	return requests, nil
}

// HasAmbiguousPart reports whether a part of path is . or .., or has one of these or nothing before its first ;.
// Some servers drop a ; and what follows it in a part, and then take such a path for another.
func HasAmbiguousPart(path string) bool {
	return slices.ContainsFunc(strings.Split(path, "/"), func(part string) bool {
		name, _, hasParameters := strings.Cut(part, ";")
		return name == "." || name == ".." || name == "" && hasParameters
	})
}

// login returns the login that a map under login describes.
func (r reader) login(value *yaml.Node) (*Login, error) {
	if value.Kind != yaml.MappingNode {
		return nil, r.refuse(value, "login takes a map, such as {file: ~/.example/login.json, key: token}")
	}
	read := &Login{Header: defaultKeyHeader}
	var adds *yaml.Node
	for _, pair := range pairsOf(value) {
		var err error
		switch pair.key.Value {
		case "file":
			read.File, err = r.pathLine("file", pair.value)
		case "key":
			read.Key, err = r.field("key", pair.value)
		case "header":
			if err = r.checkText("header", pair.value); err == nil {
				read.Header, err = r.headerName(pair.value)
			}
		case "adds":
			adds = pair.value
			read.Adds, err = r.addedHeaders(pair.value)
		case "expires":
			read.Expires, err = r.field("expires", pair.value)
		case "renew":
			read.Renew, err = r.renewCommand(pair.value)
		default:
			err = r.refuse(pair.key, "unknown key %s under login", pair.key.Value)
		}
		if err != nil {
			return nil, err
		}
	}
	if read.File.Text == "" || read.Key == nil {
		return nil, r.refuse(value, "login needs both file and key")
	}
	if read.Renew != nil && read.Expires == nil {
		return nil, r.refuse(value, "renew needs expires beside it, since it runs shortly before the key expires")
	}
	if slices.ContainsFunc(read.Adds, func(added AddedHeader) bool { return added.Name == read.Header }) {
		return nil, r.refuse(adds, "adds cannot name %s, which gets the key", read.Header)
	}
	return read, nil
}

// renewCommand returns the words of the command that node holds.
func (r reader) renewCommand(node *yaml.Node) ([]string, error) {
	if err := r.checkText("renew", node); err != nil {
		return nil, err
	}
	words := strings.Fields(node.Value)
	switch {
	case len(words) == 0:
		return nil, r.refuse(node, "renew needs a command, such as example renew")
	case strings.Contains(words[0], "/") && !filepath.IsAbs(words[0]):
		return nil, r.refuse(node, "renew begins with the name of a program or its full path, and not with %s", words[0])
	case strings.Contains(node.Value, "${"):
		return nil, r.refuse(node, "renew runs as it is written, without a shell, so a ${ is never filled in")
	}
	return words, nil
}

// addedHeaders returns the headers that a map under adds names.
func (r reader) addedHeaders(value *yaml.Node) ([]AddedHeader, error) {
	if value.Kind != yaml.MappingNode {
		return nil, r.refuse(value, "adds takes a map, such as {X-Account: tokens.account}")
	}
	var added []AddedHeader
	for _, pair := range pairsOf(value) {
		if err := r.checkText("adds", pair.key); err != nil {
			return nil, err
		}
		name, err := r.headerName(pair.key)
		if err != nil {
			return nil, err
		}
		if slices.ContainsFunc(added, func(earlier AddedHeader) bool { return earlier.Name == name }) {
			return nil, r.refuse(pair.key, "the header %s is given twice", name)
		}
		field, err := r.field("adds", pair.value)
		if err != nil {
			return nil, err
		}
		added = append(added, AddedHeader{Name: name, Field: field})
	}
	return added, nil
}

// headerName returns the header that the text in node names, with a capital letter first in each word.
func (r reader) headerName(node *yaml.Node) (string, error) {
	if !headerNameForm.MatchString(node.Value) {
		return "", r.refuse(node, "%s cannot be the name of a header", node.Value)
	}
	name := textproto.CanonicalMIMEHeaderKey(node.Value)
	if slices.Contains(messageHeaders, name) {
		return "", r.refuse(node, "%s says where a message goes or where it ends, so no login can stand there", name)
	}
	return name, nil
}

// field returns the names that lead to a text in a login file, which node holds with a dot between them.
func (r reader) field(key string, node *yaml.Node) ([]string, error) {
	if err := r.checkText(key, node); err != nil {
		return nil, err
	}
	names := strings.Split(node.Value, ".")
	if slices.Contains(names, "") {
		return nil, r.refuse(node, "%s takes names with one dot between them, as in tokens.account, and not %s", key, node.Value)
	}
	return names, nil
}
