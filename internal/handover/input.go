// input.go turns what the Go code makes a tent from into the list for the Rust program.

package handover

import (
	"slices"

	"github.com/Knatte18/tenter/internal/tent"
)

// ListOf returns the list of the tent that input describes, with no files to tell about it and no command for its end.
// The links outside are read as they are now. A program without a name stands for none.
// It takes nothing from the fields that say what the program reads and writes, or what happens while the tent lives.
func ListOf(input tent.Input) (List, error) {
	if err := tent.CheckOwnPlaces(input.List); err != nil {
		return List{}, err
	}
	ground, err := input.Ground()
	if err != nil {
		return List{}, err
	}
	list := List{
		Bwrap:         input.Bwrap,
		Filter:        input.Filter,
		Places:        slices.Concat(input.List.Places, ground.Links),
		Home:          ground.Home,
		Files:         each(ground.Files, func(one tent.File) File { return File(one) }),
		Environment:   input.List.Environment,
		SearchPath:    input.List.SearchPath,
		StartFolder:   input.List.StartFolder,
		SocketFolder:  input.SocketFolder,
		Git:           input.Git,
		ReplacesFirst: input.Program.ReplacesFirst,
		IsReadOnly:    input.IsReadOnly,
	}
	if program := input.Program; program.Name != "" {
		list.Program = &Program{Name: program.Name, Path: program.Path, Arguments: program.Arguments}
	}
	for _, relay := range input.Relays {
		list.Relays = append(list.Relays, Relay{Port: uint16(relay.Port), Socket: relay.Socket})
	}
	return list, nil
}
