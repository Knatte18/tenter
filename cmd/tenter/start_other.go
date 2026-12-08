//go:build !linux

// start_other.go refuses a start on a platform without the namespaces tenter starts a program in.

package main

import (
	"errors"

	"github.com/Knatte18/tenter/tenter"
)

// errNoNamespaces is the refusal of a start on a platform other than Linux.
var errNoNamespaces = errors.New("tenter: starting a confined program needs the namespaces of Linux")

// startConfined refuses with exitRefused, since tenter starts a confined program on Linux alone.
func startConfined(tenter.Policy, []tenter.Rule, string, []string, confinement) (int, error) {
	return exitRefused, errNoNamespaces
}

// runChild refuses with exitRefused, since tenter starts a confined program on Linux alone.
func runChild() int {
	return fail(exitRefused, errNoNamespaces)
}

// runRestrictedChild refuses with exitRefused, since tenter starts a confined program on Linux alone.
func runRestrictedChild(confinement) int {
	return fail(exitRefused, errNoNamespaces)
}
