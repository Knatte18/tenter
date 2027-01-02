// Package netlog keeps the log of what the tents of a camp ask the network for, in one file for each day.
// It writes a line for the first request of a kind and counts the rest, so that no tent can fill the disk.
// Another program reads the log, and docs/design/rust.md describes the form that the two share.
package netlog

import (
	"strings"
	"time"
)

// Outcome says what happened to a request.
type Outcome string

// The outcomes. Each that begins with "refused" is a refusal.
const (
	LetThrough Outcome = "let through"
	// NotReached means that the server gave no connection.
	NotReached            Outcome = "not reached"
	RefusedNotListed      Outcome = "refused, not listed"
	RefusedForm           Outcome = "refused, in a form that no line opens"
	RefusedLocal          Outcome = "refused, leads to this machine or the local network"
	RefusedHasRules       Outcome = "refused, the address has rules"
	RefusedNotAllowed     Outcome = "refused, not listed under allow"
	RefusedProtocol       Outcome = "refused, asks for another protocol"
	RefusedOtherName      Outcome = "refused, asks for another name than the address"
	RefusedHandshake      Outcome = "refused, no encryption was agreed on"
	RefusedNoRequest      Outcome = "refused, the connection ended before any request"
	RefusedLargeHeaders   Outcome = "refused, too large headers for an address with a login"
	RefusedWithoutLogin   Outcome = "refused, without the login of the tent"
	RefusedLoginElsewhere Outcome = "refused, with the login of the tent in another header"
	RefusedLoginMissing   Outcome = "refused, the login file is missing"
	RefusedLoginExpired   Outcome = "refused, the login has expired"
	RefusedLoginRenewing  Outcome = "refused, the login is being renewed"
	RefusedLoginUnusable  Outcome = "refused, the login file cannot be used"
	RefusedTooMany        Outcome = "refused, too many connections at once"
)

// IsRefused reports whether the outcome is a refusal.
func (outcome Outcome) IsRefused() bool {
	return strings.HasPrefix(string(outcome), "refused")
}

// Request is what the log holds about a request.
type Request struct {
	// Address has its port when that is not 443. It is empty when the request came to name none.
	Address string `json:"address,omitempty"`
	// Method and Path are given only for an address with rules. Path must not hold what follows a question mark.
	Method  string  `json:"method,omitempty"`
	Path    string  `json:"path,omitempty"`
	Outcome Outcome `json:"outcome,omitempty"`
}

// Line is one line of the log: a request, a count of requests, or a note that the file of the day is full.
type Line struct {
	Time time.Time `json:"time"`
	// Folder is where the program of the tent was started.
	// It is empty for a count over all tents, and for the note that the file is full.
	Folder string `json:"folder,omitempty"`
	// Tent is the name that the camp has given the tent. It is empty where Folder is.
	Tent string `json:"tent,omitempty"`
	Request
	// Count is how many more requests there were like the Request in the same minute.
	// It is 0 for the line of the first.
	Count int `json:"count,omitempty"`
	// Counts holds how many requests have no line of their own, by outcome. The line then has no Request.
	Counts map[Outcome]int `json:"counts,omitempty"`
	// IsFull is true when the requests of the rest of the day are only counted.
	IsFull bool `json:"full,omitempty"`
}

// What the name of a day's file consists of.
const (
	namePrefix = "network-"
	nameSuffix = ".log"
	dayForm    = time.DateOnly
)

// nameOf returns the name of the file for the day of moment, which must be in UTC.
func nameOf(moment time.Time) string {
	return namePrefix + moment.Format(dayForm) + nameSuffix
}

// dayOf returns the day that the file called name is for, and false when it is no file of the log.
func dayOf(name string) (time.Time, bool) {
	text, hasPrefix := strings.CutPrefix(name, namePrefix)
	text, hasSuffix := strings.CutSuffix(text, nameSuffix)
	day, err := time.Parse(dayForm, text)
	return day, hasPrefix && hasSuffix && err == nil
}

// OrdinaryText returns text with a question mark for each sign that is not visible ASCII or a space.
// The result is cut at longest signs.
func OrdinaryText(text string, longest int) string {
	cleaned := make([]byte, 0, min(len(text), longest))
	for _, sign := range text {
		if len(cleaned) == longest {
			break
		}
		if sign < ' ' || sign > '~' {
			sign = '?'
		}
		cleaned = append(cleaned, byte(sign))
	}
	return string(cleaned)
}
