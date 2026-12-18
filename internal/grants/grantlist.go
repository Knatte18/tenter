// grantlist.go loads the caller's grants file, the one source of what a restriction allows:
// its grant list, its read-only paths, its git_check trees, and its env, network and private sections.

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
	Required     bool                   `yaml:"required"`
	Placeholders map[string]Placeholder `yaml:"placeholders"`
	Grants       map[string]Grant       `yaml:"grants"`
	// ReadOnly holds each read-only path's entry undecoded, so a refusal of its keys can name the entry.
	ReadOnly map[string]yaml.Node `yaml:"read_only"`
	// GitCheck holds each git_check entry undecoded, so a refusal of its keys can name the entry.
	GitCheck map[string]yaml.Node `yaml:"git_check"`
	Env      *EnvPolicy           `yaml:"env"`
	Network  *NetworkPolicy       `yaml:"network"`
	Private  *PrivatePolicy       `yaml:"private"`
}

// Policy is a checked grants file: its grants, read-only paths, git_check trees and placeholders by name.
// It also holds the environment and network its program gets.
type Policy struct {
	// Required makes a start refuse when a layer of the confinement is missing on the machine.
	Required bool
	// Placeholders maps each placeholder's name to its declaration, and is nil for a file without one.
	Placeholders map[string]Placeholder
	// Grants maps each grant's name to the grant.
	Grants map[string]Grant
	// ReadOnly maps each read-only path's name to its entry, and is nil for a file without one.
	ReadOnly map[string]ReadOnlyPath
	// GitCheck maps each git_check entry's name to the entry, and is nil for a file without one.
	GitCheck map[string]GitCheckEntry
	// Env is the file's env section.
	Env EnvPolicy
	// Network is the file's network section.
	Network NetworkPolicy
	// Private is the file's private section, with no place set for a file without one.
	Private PrivatePolicy
}

// LoadPolicy answers the checked policy of the grants file at path, which is all a start built from it allows.
// It refuses an empty path and a file it cannot read, and every file ParsePolicy refuses.
func LoadPolicy(path string) (Policy, error) {
	if path == "" {
		return Policy{}, errors.New("tenter: no grants file given; the grants file lists everything a restriction allows")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Policy{}, fmt.Errorf("tenter: read the grants file %s: %w", path, err)
	}
	return ParsePolicy(path, data)
}

// ParsePolicy answers the checked policy of data, the content of the grants file at path, which names it in a refusal.
// It refuses data that is not valid YAML, and data holding more than one YAML document.
// It refuses an unknown key at any level, a key of a network section this tenter does not serve included.
// It refuses a `${` anywhere but at the opening of a path of a grant, read-only path, git_check entry or token file.
// It refuses one in a key too.
// It refuses a placeholder whose name, kind or default is not valid, naming it.
// It refuses a file that holds no grant, and a grant the grant check refuses, naming the grant.
// A grant's path may open with a declared placeholder alone.
// So may the path of a read-only path, a git_check entry and a token file.
// It refuses a read-only path with an empty name, and one with another key than path, missing and type, naming the entry.
// It refuses a read-only path without a path, or with a path a grant's path may not hold.
// It refuses one with another missing value or a type other than file, and missing: forbid on a path holding a `*`.
// It refuses a git_check entry with an empty name, another key than path or no path, naming the entry.
// It refuses one whose path a grant's path may not hold, or that holds a `*`.
// It refuses a file without an env or a network section, and a section the env or network check refuses.
// It refuses a network.proxy.untrusted.hosts key with no value.
// It refuses a private place with no access, or with an access a grant does not take.
func ParsePolicy(path string, data []byte) (Policy, error) {
	file, err := decodePolicyFile(data)
	if err != nil {
		return Policy{}, fmt.Errorf("tenter: the grants file %s is not valid: %w", path, err)
	}
	if err := checkPlaceholderPlaces(data); err != nil {
		return Policy{}, fmt.Errorf("tenter: the grants file %s %w", path, err)
	}
	if err := checkPlaceholders(file.Placeholders); err != nil {
		return Policy{}, fmt.Errorf("tenter: the grants file %s %w", path, err)
	}
	if len(file.Grants) == 0 {
		return Policy{}, fmt.Errorf("tenter: the grants file %s holds no grant", path)
	}
	for _, name := range slices.Sorted(maps.Keys(file.Grants)) {
		if err := checkGrant(file.Grants[name], file.Placeholders); err != nil {
			return Policy{}, fmt.Errorf("tenter: the grant %s in %s %w", name, path, err)
		}
	}
	var readOnly map[string]ReadOnlyPath
	for _, name := range slices.Sorted(maps.Keys(file.ReadOnly)) {
		if name == "" {
			return Policy{}, fmt.Errorf("tenter: the grants file %s names a read-only path with an empty name", path)
		}
		entry, err := decodeReadOnlyPath(file.ReadOnly[name], file.Placeholders)
		if err != nil {
			return Policy{}, fmt.Errorf("tenter: the read-only path %s in %s %w", name, path, err)
		}
		if readOnly == nil {
			readOnly = map[string]ReadOnlyPath{}
		}
		readOnly[name] = entry
	}
	var gitCheck map[string]GitCheckEntry
	for _, name := range slices.Sorted(maps.Keys(file.GitCheck)) {
		if name == "" {
			return Policy{}, fmt.Errorf("tenter: the grants file %s names a git_check entry with an empty name", path)
		}
		entry, err := decodeGitCheckEntry(file.GitCheck[name], file.Placeholders)
		if err != nil {
			return Policy{}, fmt.Errorf("tenter: the git_check entry %s in %s %w", name, path, err)
		}
		if gitCheck == nil {
			gitCheck = map[string]GitCheckEntry{}
		}
		gitCheck[name] = entry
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
	if err := CheckNetwork(*file.Network, file.Placeholders); err != nil {
		return Policy{}, fmt.Errorf("tenter: the grants file %s %w", path, err)
	}
	if err := checkHostsKey(data); err != nil {
		return Policy{}, fmt.Errorf("tenter: the grants file %s %w", path, err)
	}
	var private PrivatePolicy
	if file.Private != nil {
		private = *file.Private
	}
	if err := checkPrivate(private); err != nil {
		return Policy{}, fmt.Errorf("tenter: the grants file %s %w", path, err)
	}
	return Policy{
		Required: file.Required, Placeholders: file.Placeholders, Grants: file.Grants, ReadOnly: readOnly,
		GitCheck: gitCheck, Env: *file.Env, Network: *file.Network, Private: private,
	}, nil
}

// checkHostsKey refuses data, a grants file, whose network.proxy.untrusted.hosts key holds no value.
// Such a key decodes as an absent one does, which would let a CONNECT name any host.
// The refusal reads as a predicate on the file.
func checkHostsKey(data []byte) error {
	// Only the undecoded node tells a key with no value from an absent key.
	var file struct {
		Network struct {
			Proxy struct {
				Untrusted struct {
					Hosts yaml.Node `yaml:"hosts"`
				} `yaml:"untrusted"`
			} `yaml:"proxy"`
		} `yaml:"network"`
	}
	if err := yaml.Unmarshal(data, &file); err != nil {
		return fmt.Errorf("is not valid: %w", err)
	}
	hosts := file.Network.Proxy.Untrusted.Hosts
	if !hosts.IsZero() && hosts.ShortTag() == "!!null" {
		return errors.New("sets network.proxy.untrusted.hosts to no value; write [] for no host, or leave the key out")
	}
	return nil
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
