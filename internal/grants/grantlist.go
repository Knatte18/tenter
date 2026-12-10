// grantlist.go loads the caller's grants file, the one source of what a restriction allows:
// its grant list, its read-only paths, and its env and network sections.

package grants

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"

	"gopkg.in/yaml.v3"
)

// policyFile is the shape of a grants file.
// A section the file leaves out, or sets to null, decodes to nil.
type policyFile struct {
	Grants map[string]Grant `yaml:"grants"`
	// ReadOnly holds each read-only path's entry undecoded, so a refusal of its keys can name the entry.
	ReadOnly map[string]yaml.Node `yaml:"read_only"`
	Env      *EnvPolicy           `yaml:"env"`
	Network  *NetworkPolicy       `yaml:"network"`
}

// Policy is a checked grants file: its grants and read-only paths by name.
// It also holds the environment and network its program gets.
type Policy struct {
	// Grants maps each grant's name to the grant.
	Grants map[string]Grant
	// ReadOnly maps each read-only path's name to its entry, and is nil for a file without one.
	ReadOnly map[string]ReadOnlyPath
	// Env is the file's env section.
	Env EnvPolicy
	// Network is the file's network section.
	Network NetworkPolicy
}

// LoadPolicy answers the checked policy of the grants file at path, which is all a start built from it allows.
// It refuses an empty path, a file it cannot read, and one that is not valid YAML.
// It refuses a file holding more than one YAML document.
// It refuses an unknown key at any level, a key of a network section this tenter does not serve included.
// It refuses a file that holds no grant, and a grant the grant check refuses, naming the grant.
// It refuses a read-only path with an empty name, and one with another key than path and missing, naming the entry.
// It refuses a read-only path without a path, with a path a grant's path may not hold or with another missing value.
// It refuses a file without an env or a network section, and a section the env or network check refuses.
func LoadPolicy(path string) (Policy, error) {
	if path == "" {
		return Policy{}, errors.New("tenter: no grants file given; the grants file lists everything a restriction allows")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Policy{}, fmt.Errorf("tenter: read the grants file %s: %w", path, err)
	}
	file, err := decodePolicyFile(data)
	if err != nil {
		return Policy{}, fmt.Errorf("tenter: the grants file %s is not valid: %w", path, err)
	}
	if len(file.Grants) == 0 {
		return Policy{}, fmt.Errorf("tenter: the grants file %s holds no grant", path)
	}
	for _, name := range slices.Sorted(maps.Keys(file.Grants)) {
		if err := checkGrant(file.Grants[name]); err != nil {
			return Policy{}, fmt.Errorf("tenter: the grant %s in %s %w", name, path, err)
		}
	}
	var readOnly map[string]ReadOnlyPath
	for _, name := range slices.Sorted(maps.Keys(file.ReadOnly)) {
		if name == "" {
			return Policy{}, fmt.Errorf("tenter: the grants file %s names a read-only path with an empty name", path)
		}
		entry, err := decodeReadOnlyPath(file.ReadOnly[name])
		if err != nil {
			return Policy{}, fmt.Errorf("tenter: the read-only path %s in %s %w", name, path, err)
		}
		if readOnly == nil {
			readOnly = map[string]ReadOnlyPath{}
		}
		readOnly[name] = entry
	}
	if file.Env == nil {
		return Policy{}, fmt.Errorf("tenter: the grants file %s holds no env section", path)
	}
	if err := CheckEnv(*file.Env); err != nil {
		return Policy{}, fmt.Errorf("tenter: the grants file %s %w", path, err)
	}
	if file.Network == nil {
		return Policy{}, fmt.Errorf("tenter: the grants file %s holds no network section", path)
	}
	if err := CheckNetwork(*file.Network); err != nil {
		return Policy{}, fmt.Errorf("tenter: the grants file %s %w", path, err)
	}
	return Policy{Grants: file.Grants, ReadOnly: readOnly, Env: *file.Env, Network: *file.Network}, nil
}

// LoadGrants answers the grant list of the grants file at path by name, which is all a restriction built from it allows.
// It refuses an empty path, a file it cannot read, and one that is not valid YAML.
// It refuses a file holding more than one YAML document, and an unknown key at any level.
// It refuses a file that holds no grant, and a grant that is not valid, naming the grant.
// It refuses a file without valid env and network sections.
func LoadGrants(path string) (map[string]Grant, error) {
	policy, err := LoadPolicy(path)
	if err != nil {
		return nil, err
	}
	return policy.Grants, nil
}

// decodePolicyFile decodes data as a grants file, refusing a key no field of the file's shape holds.
// It refuses data that holds more than one YAML document.
// Empty data decodes to a file with no section.
func decodePolicyFile(data []byte) (policyFile, error) {
	var file policyFile
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&file); err != nil {
		if errors.Is(err, io.EOF) {
			return policyFile{}, nil
		}
		return policyFile{}, err
	}
	switch err := decoder.Decode(new(yaml.Node)); {
	case errors.Is(err, io.EOF):
		return file, nil
	case err != nil:
		return policyFile{}, err
	default:
		return policyFile{}, errors.New("holds more than one YAML document")
	}
}
