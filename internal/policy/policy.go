// Package policy turns the bytes of a policy or a pack into typed lines, each with its file and line number.
// It refuses what breaks a rule of form, and it reads no file and looks up no path.
// A path line keeps its text as written until it is resolved with the variables and the home folder of a run.
package policy

import (
	"fmt"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Position is a place in a policy or a pack.
type Position struct {
	File string
	// Line counts from 1, and is 0 when only the file is known.
	Line int
}

// Refuse returns a LineError that gives reason for refusing what stands at the position.
func (position Position) Refuse(reason string) error {
	return &LineError{Position: position, Reason: reason}
}

// LineError says which line of which file breaks a rule, and why.
// Its text can hold any character that the file holds.
type LineError struct {
	Position
	Reason string
}

// Error implements error.
func (e *LineError) Error() string {
	if e.Line == 0 {
		return fmt.Sprintf("%s: %s", e.File, e.Reason)
	}
	return fmt.Sprintf("%s:%d: %s", e.File, e.Line, e.Reason)
}

// Policy is a policy that keeps the rules of form.
type Policy struct {
	Path  PathLine
	Packs []Name
	Lines
}

// Lines holds what a policy and a pack can both list, each in the order of the file.
type Lines struct {
	Write    []PathLine
	Read     []PathLine
	Sockets  []PathLine
	Exclude  []PathLine
	Scripts  []PathLine
	Commands []Name
	Network  []Address
	Entries  []Entry
	// EveryAddress is where the policy opens every address, and nil when it does not.
	EveryAddress *Position
	Env          []Variable
	Files        []PutInFile
}

// Name is the name of a pack or a program.
type Name struct {
	Position
	Text string
}

// Variable is an environment variable let into the tent.
type Variable struct {
	Position
	Name string
	// Value is as written, so a leading ~ and ${folder-as-name} are not filled in.
	Value string
	// HasValue is false when the variable gets the value it has outside.
	HasValue bool
}

// PutInFile is a ready-made file and its place in the tent.
type PutInFile struct {
	Place PathLine
	// Source is relative to the folder that holds the ready-made files, and never leads out of it.
	Source string
}

// ReadPolicy returns the lines of the policy in content.
// file is the name the policy has in positions and errors.
// Variables in path lines are not looked up.
func ReadPolicy(file string, content []byte) (Policy, error) {
	r := reader{file: file}
	policy := Policy{}
	pairs, err := r.pairs(content)
	if err != nil {
		return Policy{}, err
	}
	hasPath := false
	for _, pair := range pairs {
		switch pair.key.Value {
		case "path":
			hasPath = true
			policy.Path, err = r.pathLine("path", pair.value)
		case "packs":
			policy.Packs, err = r.packNames(pair.value)
		default:
			err = r.addLine(&policy.Lines, pair)
		}
		if err != nil {
			return Policy{}, err
		}
	}
	if !hasPath {
		return Policy{}, Position{File: file, Line: 1}.Refuse("the policy has no path line, such as path: ..")
	}
	return policy, nil
}

// ReadPack returns the lines of the pack in content.
// file is the name the pack has in positions and errors.
// Variables in path lines are not looked up.
func ReadPack(file string, content []byte) (Lines, error) {
	r := reader{file: file, inPack: true}
	lines := Lines{}
	pairs, err := r.pairs(content)
	if err != nil {
		return Lines{}, err
	}
	for _, pair := range pairs {
		if key := pair.key.Value; key == "path" || key == "packs" {
			return Lines{}, r.refuse(pair.key, "only the policy can have a %s line, not a pack", key)
		}
		if err := r.addLine(&lines, pair); err != nil {
			return Lines{}, err
		}
	}
	return lines, nil
}

// addLine adds what one key lists to lines.
func (r reader) addLine(lines *Lines, pair pair) error {
	var err error
	switch pair.key.Value {
	case "write":
		lines.Write, err = r.pathLines("write", pair.value)
	case "read":
		lines.Read, err = r.pathLines("read", pair.value)
	case "sockets":
		lines.Sockets, err = r.pathLines("sockets", pair.value)
	case "exclude":
		lines.Exclude, err = r.pathLines("exclude", pair.value)
	case "scripts":
		lines.Scripts, err = r.pathLines("scripts", pair.value)
	case "commands":
		lines.Commands, err = r.commands(pair.value)
	case "network":
		err = r.addNetwork(lines, pair.value)
	case "env":
		lines.Env, err = r.variables(pair.value)
	case "files":
		lines.Files, err = r.putInFiles(pair.value)
	default:
		err = r.refuse(pair.key, "unknown key %s", pair.key.Value)
	}
	return err
}

// packNames returns the packs a list names.
func (r reader) packNames(value *yaml.Node) ([]Name, error) {
	entries, err := r.entries("packs", value)
	if err != nil {
		return nil, err
	}
	names := make([]Name, 0, len(entries))
	for _, entry := range entries {
		if !packNameForm.MatchString(entry.Value) {
			return nil, r.refuse(entry, "%s cannot be the name of a pack: use letters, digits, '-', '_' and '.'", entry.Value)
		}
		names = append(names, Name{Position: r.at(entry), Text: entry.Value})
	}
	return names, nil
}

// commands returns the programs a list names.
func (r reader) commands(value *yaml.Node) ([]Name, error) {
	entries, err := r.entries("commands", value)
	if err != nil {
		return nil, err
	}
	names := make([]Name, 0, len(entries))
	for _, entry := range entries {
		name := entry.Value
		if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/*") || strings.Contains(name, "${") {
			return nil, r.refuse(entry, "commands takes the bare names of programs, such as git, and not %s", name)
		}
		names = append(names, Name{Position: r.at(entry), Text: name})
	}
	return names, nil
}
