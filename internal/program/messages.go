// messages.go holds the messages between the camp daemon and its helpers, each one JSON object on a line.
// Bytes are in base64, and every field is written.

package program

import (
	"encoding/json"

	"github.com/Knatte18/tenter/internal/form"
)

// HelperVersion is the version of the messages.
const HelperVersion = 1

// The kinds of messages, but for the first of each side, which have none.
const (
	ServeKind  = "serve"
	ServesKind = "serves"
	ForgetKind = "forget"
	WaitKind   = "wait"
	WaitedKind = "waited"
	ReportKind = "report"
)

// WaitResult says what came of waiting for a login to be renewed.
type WaitResult string

// The results of waiting for a login.
const (
	// Renewed means that the login file is worth reading again.
	Renewed WaitResult = "renewed"
	// StillRenewing means that it can help to ask again.
	StillRenewing WaitResult = "still-renewing"
	// NotRenewed means that tries to renew the login have not helped.
	NotRenewed WaitResult = "not-renewed"
)

// FirstMessage is the first that the daemon says to a helper.
type FirstMessage struct {
	Version int `json:"version"`
	// Environment holds the variables that the camp was started with, each as NAME=value.
	// It is empty for a helper that may not know them.
	Environment []form.Bytes `json:"environment"`
}

// ReadyMessage is a helper's answer to the first message.
type ReadyMessage struct {
	Version int `json:"version"`
	// Refusal says why the helper is not ready, and is nil when it is.
	Refusal *form.Bytes `json:"refusal"`
}

// guardServeMessage asks the git guard to serve a tent.
type guardServeMessage struct {
	Message      string          `json:"message"`
	Tent         form.Bytes      `json:"tent"`
	SocketFolder form.Bytes      `json:"socket_folder"`
	Bwrap        form.Bytes      `json:"bwrap"`
	Git          *form.Bytes     `json:"git"`
	List         json.RawMessage `json:"list"`
}

// ProxyServeMessage asks the proxy to serve a tent.
type ProxyServeMessage struct {
	Message string `json:"message"`
	// Tent is the name that the tent has in its camp.
	Tent form.Bytes `json:"tent"`
	// SocketFolder is the full path of the folder for the tent's sockets.
	SocketFolder form.Bytes `json:"socket_folder"`
	// Network is the part of the tent's finished list that is about the network, in its JSON form.
	Network json.RawMessage `json:"network"`
}

// ServesMessage says whether a helper serves a tent.
type ServesMessage struct {
	Message string     `json:"message"`
	Tent    form.Bytes `json:"tent"`
	// Refusal says why the helper does not serve the tent, and is nil when it does.
	Refusal *form.Bytes `json:"refusal"`
}

// ForgetMessage tells a helper that a tent has ended.
type ForgetMessage struct {
	Message string     `json:"message"`
	Tent    form.Bytes `json:"tent"`
}

// WaitMessage says that the key in the login file of an entry has expired, and asks to be told when it is renewed.
type WaitMessage struct {
	Message string `json:"message"`
	// Number tells the question from others of the same helper.
	Number int        `json:"number"`
	Tent   form.Bytes `json:"tent"`
	// Entry is the place of the entry among those of the tent, and 0 for the first.
	Entry int `json:"entry"`
}

// WaitedMessage answers a WaitMessage.
type WaitedMessage struct {
	Message string     `json:"message"`
	Number  int        `json:"number"`
	Result  WaitResult `json:"result"`
}

// ReportMessage holds a text for the file of faults, which is not escaped.
type ReportMessage struct {
	Message string     `json:"message"`
	Text    form.Bytes `json:"text"`
}

// ReadMessage puts the message that line holds in message, which must be a pointer to one of the types for them.
// It refuses a line with a field that the type has not, or without one that it has.
func ReadMessage(line []byte, message any) error {
	if err := json.Unmarshal(line, message); err != nil {
		return err
	}
	return form.CheckFields(line, message)
}
