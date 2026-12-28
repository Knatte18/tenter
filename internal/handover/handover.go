// Package handover holds the list that the Rust program makes a tent from, and writes it in the form that program reads.
// It also reads what that program tells about how the tent went.
// It also gives orders to a tent that takes them, and reads the answers.
// All these forms are described in docs/design/rust.md, and both sides must be of the same version.
package handover

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/tenter/internal/place"
)

// version is the form of the list.
const version = 1

// List is everything that one tent is made from. A path in it is full and clean, unless its field says otherwise.
type List struct {
	Bwrap string
	// Filter is the system call filter, in the kernel's own format.
	Filter []byte
	// Places can come in any order, and no two have the same path. Their Decider is not handed over.
	Places []place.Place
	// Home is the looked-up path of the home folder, which is an empty folder in memory in the tent.
	Home  string
	Files []File
	// Environment holds every variable but PATH.
	Environment []place.Variable
	SearchPath  []string
	StartFolder string
	// Program is nil when the tent is made, checked and ended, or takes orders.
	Program *Program

	// SocketFolder holds the sockets that lead out of the tent. When it is empty, the tent has no way out.
	SocketFolder string
	// Relays need a SocketFolder, and no two have the same port.
	Relays []Relay

	// OutcomeFile is where it is written how the tent went. It may be empty.
	OutcomeFile string
	// FirstProcessFile is where the tent's first process is written before the program starts. It may be empty.
	FirstProcessFile string
	// AtEnd is what the Rust program becomes when the tent is gone. It may be nil.
	AtEnd *Command

	// Git is the file that the git shim is laid over. When it is empty, the tent has no git.
	Git string

	// ReplacesFirst makes the program take the place of the tent's first one. The program's path must then be full.
	ReplacesFirst bool
	// IsReadOnly closes /tmp, /dev and the home folder for writing too.
	IsReadOnly bool
	// Orders is nil for a tent that takes none, and Program is nil for one that does.
	Orders *Orders
}

// File is a small file that tenter writes in the tent, and that nobody can change there.
type File struct {
	Path    string
	Content []byte
}

// Program is what a tent is made for.
type Program struct {
	Name string
	// Path is full or seen from the start folder. When it is empty, the name is looked up in the search path.
	Path string
	// Arguments do not hold the name.
	Arguments []string
}

// Relay is a port on the tent's own address, and the socket that its connections are carried to.
type Relay struct {
	// Port is above 0.
	Port uint16
	// Socket is the name of the socket in the socket folder.
	Socket string
}

// Command is a program outside the tent.
type Command struct {
	Path string
	// Arguments do not hold the name.
	Arguments []string
}

// Orders says where a tent takes orders from.
type Orders struct {
	// Socket is the number of the open socket that they come on.
	Socket uint32
	// Filter is the system call filter that the program of each order gets.
	Filter []byte
}

// raw is text or content of any bytes, which JSON has in base64.
type raw string

// MarshalJSON implements json.Marshaler.
func (text raw) MarshalJSON() ([]byte, error) {
	return json.Marshal([]byte(text))
}

// form is a list as it is written. What a pointer leads to may be absent, and is then null.
type form struct {
	Version          int            `json:"version"`
	Bwrap            raw            `json:"bwrap"`
	Filter           raw            `json:"filter"`
	Places           []placeForm    `json:"places"`
	Home             raw            `json:"home"`
	Files            []fileForm     `json:"files"`
	Environment      []variableForm `json:"environment"`
	SearchPath       []raw          `json:"search_path"`
	StartFolder      raw            `json:"start_folder"`
	Program          *programForm   `json:"program"`
	SocketFolder     *raw           `json:"socket_folder"`
	Relays           []relayForm    `json:"relays"`
	OutcomeFile      *raw           `json:"outcome_file"`
	FirstProcessFile *raw           `json:"first_process_file"`
	AtEnd            *commandForm   `json:"at_end"`
	Git              *raw           `json:"git"`
	ReplacesFirst    bool           `json:"replaces_first"`
	ReadOnly         bool           `json:"read_only"`
	Orders           *uint32        `json:"orders"`
	OrderFilter      *raw           `json:"order_filter"`
}

// placeForm is a place as it is written.
type placeForm struct {
	Path    raw    `json:"path"`
	Kind    string `json:"kind"`
	Target  *raw   `json:"target"`
	Content *raw   `json:"content"`
}

// fileForm is a File as it is written.
type fileForm struct {
	Path    raw `json:"path"`
	Content raw `json:"content"`
}

// variableForm is a variable as it is written.
type variableForm struct {
	Name  raw `json:"name"`
	Value raw `json:"value"`
}

// programForm is a Program as it is written.
type programForm struct {
	Name      raw   `json:"name"`
	Path      *raw  `json:"path"`
	Arguments []raw `json:"arguments"`
}

// relayForm is a Relay as it is written.
type relayForm struct {
	Port   uint16 `json:"port"`
	Socket raw    `json:"socket"`
}

// commandForm is a Command as it is written.
type commandForm struct {
	Path      raw   `json:"path"`
	Arguments []raw `json:"arguments"`
}

// Encode returns the list in the form that the Rust program reads.
func (list List) Encode() ([]byte, error) {
	written := form{
		Version:          version,
		Bwrap:            raw(list.Bwrap),
		Filter:           raw(list.Filter),
		Places:           each(sorted(list.Places), formOfPlace),
		Home:             raw(list.Home),
		Files:            each(list.Files, func(one File) fileForm { return fileForm{raw(one.Path), raw(one.Content)} }),
		Environment:      each(list.Environment, formOfVariable),
		SearchPath:       raws(list.SearchPath),
		StartFolder:      raw(list.StartFolder),
		SocketFolder:     orNull(list.SocketFolder),
		Relays:           each(list.Relays, func(one Relay) relayForm { return relayForm{one.Port, raw(one.Socket)} }),
		OutcomeFile:      orNull(list.OutcomeFile),
		FirstProcessFile: orNull(list.FirstProcessFile),
		Git:              orNull(list.Git),
		ReplacesFirst:    list.ReplacesFirst,
		ReadOnly:         list.IsReadOnly,
	}
	if program := list.Program; program != nil {
		written.Program = &programForm{raw(program.Name), orNull(program.Path), raws(program.Arguments)}
	}
	if command := list.AtEnd; command != nil {
		written.AtEnd = &commandForm{raw(command.Path), raws(command.Arguments)}
	}
	if orders := list.Orders; orders != nil {
		filter := raw(orders.Filter)
		written.Orders, written.OrderFilter = &orders.Socket, &filter
	}
	return json.Marshal(written)
}

// sorted returns the places in the order of their paths, compared part by part between the slashes.
// A folder then comes right before all that lies in it.
func sorted(places []place.Place) []place.Place {
	return slices.SortedFunc(slices.Values(places), func(one, other place.Place) int {
		return slices.Compare(strings.Split(one.Path, "/"), strings.Split(other.Path, "/"))
	})
}

// formOfPlace returns a place as it is written.
func formOfPlace(one place.Place) placeForm {
	written := placeForm{Path: raw(one.Path), Kind: wordFor(one.Kind), Target: orNull(one.Target)}
	// A file put in may be empty.
	if one.Kind == place.PutIn || len(one.Content) > 0 {
		content := raw(one.Content)
		written.Content = &content
	}
	return written
}

// wordFor returns the word that stands for a kind.
func wordFor(kind place.Kind) string {
	switch kind {
	case place.Read:
		return "read"
	case place.Write:
		return "write"
	case place.ClosedFolder:
		return "closed-folder"
	case place.ClosedFile:
		return "closed-file"
	case place.Locked:
		return "locked"
	case place.Link:
		return "link"
	case place.PutIn:
		return "put-in"
	case place.EmptyFolder:
		return "empty-folder"
	case place.Sockets:
		return "sockets"
	}
	panic(fmt.Sprintf("a place has the unknown kind %d", kind))
}

// formOfVariable returns a variable as it is written.
func formOfVariable(one place.Variable) variableForm {
	return variableForm{raw(one.Name), raw(one.Value)}
}

// raws returns each of texts as it is written.
func raws(texts []string) []raw {
	return each(texts, func(text string) raw { return raw(text) })
}

// orNull returns text as it is written, and nil when it is empty.
func orNull(text string) *raw {
	if text == "" {
		return nil
	}
	written := raw(text)
	return &written
}

// each returns what convert gives for each of all. The result is never nil, which JSON would have as null.
func each[From, To any](all []From, convert func(From) To) []To {
	converted := make([]To, 0, len(all))
	for _, one := range all {
		converted = append(converted, convert(one))
	}
	return converted
}
