// Package handover holds the list that the Rust program makes a tent from, and writes it in the form that program reads.
// The list says what is to be made, and what tenter knows about the tent, its user and the machine.
// It also reads what that program tells about how the tent went.
// It also gives orders to a tent that takes them, and reads the answers.
// All these forms are described in docs/design/rust.md, and both sides must be of the same version.
package handover

import (
	"encoding/json"

	"github.com/Knatte18/tenter/internal/form"
	"github.com/Knatte18/tenter/internal/place"
)

// listVersion is the form of the list.
const listVersion = 2

// Kind is what a list has made. It decides the system call filter, and what the tent does.
type Kind string

const (
	// Tent runs its Program beside the tent's first one.
	Tent Kind = "tent"
	// RoomForTheCommand has its Program take the place of the tent's first one, and that program can start no other.
	// The program's path must be full.
	RoomForTheCommand Kind = "room-for-the-command"
	// RoomForQuestions takes orders and has no Program. Nothing can be written in its /tmp, /dev and home folder,
	// and the program of an order can start no other.
	RoomForQuestions Kind = "room-for-questions"
)

// List is everything that one tent is made from. A path in it is full and clean, unless its field says otherwise.
type List struct {
	Kind Kind
	// Finished is the finished list. Its places can come in any order, but no two have the same path.
	Finished place.List
	// Bwrap must lie where no agent can write.
	Bwrap string
	User  User
	// Explanation is what the agent can read about its tent.
	Explanation string
	// Certificates are those that a variable under trust leads to. When there are none, the tent has no file for them.
	Certificates []byte
	// Git is the looked-up path of the file that the name git leads to in the tent, and that the git shim is laid over.
	// When it is empty, the tent has no git.
	Git string
	// GitSettings are the settings of git that hold for the whole tent. When it is empty, the tent has no file for them.
	GitSettings string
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

	// Orders is the number of the open socket that a RoomForQuestions takes orders from, and nil for any other kind.
	Orders *uint32
}

// User is the user who owns the tent.
type User struct {
	Name string
	// Number and Group are those the user has outside.
	Number, Group int
	// Home is the full path of the home folder, which may lead through links.
	Home string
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

// raw is the short name that the forms here have for text or content of any bytes.
type raw = form.Bytes

// listForm is a List as it is written. What a pointer leads to may be absent, and is then null.
type listForm struct {
	Version          int             `json:"version"`
	Kind             Kind            `json:"kind"`
	Finished         json.RawMessage `json:"finished"`
	Bwrap            raw             `json:"bwrap"`
	User             userForm        `json:"user"`
	Explanation      raw             `json:"explanation"`
	Certificates     *raw            `json:"certificates"`
	Git              *raw            `json:"git"`
	GitSettings      *raw            `json:"git_settings"`
	Program          *programForm    `json:"program"`
	SocketFolder     *raw            `json:"socket_folder"`
	Relays           []relayForm     `json:"relays"`
	OutcomeFile      *raw            `json:"outcome_file"`
	FirstProcessFile *raw            `json:"first_process_file"`
	AtEnd            *commandForm    `json:"at_end"`
	Orders           *uint32         `json:"orders"`
}

// userForm is a User as it is written.
type userForm struct {
	Name   raw `json:"name"`
	Number int `json:"number"`
	Group  int `json:"group"`
	Home   raw `json:"home"`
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
	finished, err := list.Finished.Encode()
	if err != nil {
		return nil, err
	}
	written := listForm{
		Version:          listVersion,
		Kind:             list.Kind,
		Finished:         finished,
		Bwrap:            raw(list.Bwrap),
		User:             userForm{raw(list.User.Name), list.User.Number, list.User.Group, raw(list.User.Home)},
		Explanation:      raw(list.Explanation),
		Certificates:     form.OrNull(raw(list.Certificates)),
		Git:              form.OrNull(raw(list.Git)),
		GitSettings:      form.OrNull(raw(list.GitSettings)),
		SocketFolder:     form.OrNull(raw(list.SocketFolder)),
		Relays:           form.Each(list.Relays, func(one Relay) relayForm { return relayForm{one.Port, raw(one.Socket)} }),
		OutcomeFile:      form.OrNull(raw(list.OutcomeFile)),
		FirstProcessFile: form.OrNull(raw(list.FirstProcessFile)),
		Orders:           list.Orders,
	}
	if program := list.Program; program != nil {
		written.Program = &programForm{raw(program.Name), form.OrNull(raw(program.Path)), form.Texts(program.Arguments)}
	}
	if command := list.AtEnd; command != nil {
		written.AtEnd = &commandForm{raw(command.Path), form.Texts(command.Arguments)}
	}
	return json.Marshal(written)
}
