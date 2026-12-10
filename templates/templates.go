// Package templates holds the grants files `tenter init` writes, embedded so the binary carries them.
// Each template is the file `<name>.yaml` of this directory, a commented grants file.
// A template names the program's work directory through the placeholder workdir.
package templates

import (
	"embed"
	"io/fs"
	"strings"
)

// extension ends the file name of every template.
const extension = ".yaml"

//go:embed *.yaml
var files embed.FS

// Names answers the name of every template, sorted.
func Names() []string {
	entries, err := fs.ReadDir(files, ".")
	if err != nil {
		panic(err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, strings.TrimSuffix(entry.Name(), extension))
	}
	return names
}

// Lookup answers the content of the template named name, and false when no template has that name.
func Lookup(name string) ([]byte, bool) {
	content, err := files.ReadFile(name + extension)
	return content, err == nil
}
