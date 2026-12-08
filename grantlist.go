// grantlist.go loads a grant list from the caller's grants file, the one source of what a restriction allows.

package tenter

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

// grantList is the shape of a grants file: one top-level key holding a map of grant names to grants.
type grantList struct {
	Grants map[string]Grant `yaml:"grants"`
}

// LoadGrants answers the grant list of the grants file at path by name, which is all a restriction built from it allows.
// It refuses an empty path, and a file that holds no grant.
// It refuses a file it cannot read, one that is not valid YAML, and one holding an unknown key at any level.
// It refuses a file holding more than one YAML document.
// It refuses a grant the grant check refuses, naming the grant.
func LoadGrants(path string) (map[string]Grant, error) {
	if path == "" {
		return nil, errors.New("tenter: no grants file given; the grants file lists everything a restriction allows")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("tenter: read the grants file %s: %w", path, err)
	}
	grants, err := decodeGrantList(data)
	if err != nil {
		return nil, fmt.Errorf("tenter: the grants file %s is not valid: %w", path, err)
	}
	if len(grants) == 0 {
		return nil, fmt.Errorf("tenter: the grants file %s holds no grant", path)
	}
	for _, name := range slices.Sorted(maps.Keys(grants)) {
		if err := checkGrant(grants[name]); err != nil {
			return nil, fmt.Errorf("tenter: the grant %s in %s %w", name, path, err)
		}
	}
	return grants, nil
}

// decodeGrantList decodes data as a grants file, refusing a key no field of the file's shape holds.
// It refuses data that holds more than one YAML document.
// Empty data holds no grant.
func decodeGrantList(data []byte) (map[string]Grant, error) {
	var list grantList
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&list); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, nil
		}
		return nil, err
	}
	switch err := decoder.Decode(new(yaml.Node)); {
	case errors.Is(err, io.EOF):
		return list.Grants, nil
	case err != nil:
		return nil, err
	default:
		return nil, errors.New("holds more than one YAML document")
	}
}
