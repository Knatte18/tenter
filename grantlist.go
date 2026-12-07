// grantlist.go loads a grant list: the embedded default list, with a caller's grants file merged over it by name.

package tenter

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"

	"gopkg.in/yaml.v3"
)

//go:embed default_grants.yaml
var defaultGrantList []byte

// grantList is the shape of a grants file: one top-level key holding a map of grant names to grants.
type grantList struct {
	Grants map[string]Grant `yaml:"grants"`
}

// LoadGrants answers the grant list by name: the default list, with the grants file at path merged over it.
// A grant under a new name adds to the defaults, and one under a default's name replaces that grant whole.
// An empty path loads the defaults alone.
// It refuses a file it cannot read, one that is not valid YAML, and one holding an unknown key at any level.
// It refuses a file holding more than one YAML document.
// It refuses a grant the grant check refuses, naming the grant.
func LoadGrants(path string) (map[string]Grant, error) {
	grants, err := decodeGrantList(defaultGrantList)
	if err != nil {
		panic(fmt.Sprintf("tenter: the default grant list does not decode: %v", err))
	}
	if path == "" {
		return grants, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("tenter: read the grants file %s: %w", path, err)
	}
	own, err := decodeGrantList(data)
	if err != nil {
		return nil, fmt.Errorf("tenter: the grants file %s is not valid: %w", path, err)
	}
	for _, name := range slices.Sorted(maps.Keys(own)) {
		if err := checkGrant(own[name]); err != nil {
			return nil, fmt.Errorf("tenter: the grant %s in %s %w", name, path, err)
		}
	}
	maps.Copy(grants, own)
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
