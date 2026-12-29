// writers_test.go tests which programs may renew a login.

package login_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/tenter/internal/camp"
	"github.com/Knatte18/tenter/internal/login"
	"github.com/Knatte18/tenter/internal/place"
)

func TestRenewProgramThatAnAgentCouldReplaceIsRefused(t *testing.T) {
	t.Parallel()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, folder := range []string{"agent/deep", "safe"} {
		if err := os.MkdirAll(filepath.Join(base, folder), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range map[string]string{
		"safe/plain": "#! /bin/sh -e\n", "safe/by-agent": "#!" + base + "/agent/run -x\n", "agent/run": "",
		"safe/by-script": "#!" + base + "/safe/by-agent", "safe/run": "", "safe/relative": "#!sh\n",
		"safe/by-none": "#!" + base + "/none\n",
	} {
		if err := os.WriteFile(filepath.Join(base, name), []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// An agent can replace agent/deep by a link, and then decides where the way goes on.
	for name, target := range map[string]string{"safe/through": base + "/agent/deep/../../safe/run", "agent/to-safe": "../safe/run"} {
		if err := os.Symlink(target, filepath.Join(base, name)); err != nil {
			t.Fatal(err)
		}
	}
	writer := login.Writer{
		Tent: &camp.CampTent{Tent: camp.Tent{ProcessID: 7}, Camp: camp.Camp{TenterFolder: "/other/_tenter"}},
		List: place.List{Widest: []place.Place{
			{Path: base, Kind: place.Read},
			{Path: base + "/agent", Kind: place.Write, Decider: place.Position{File: "policy", Line: 3}}}},
	}
	const byAgent = "in the camp of /other/_tenter, opens for writing (policy:3)"
	for _, tt := range []struct {
		// command has BASE for the test's folder.
		command string
		// reason is part of the error, and empty when the program can be started.
		reason string
	}{
		{"plain ok", ""},
		{"BASE/safe/run", ""},
		{"by-agent", byAgent},
		{"by-script", byAgent},
		{"through", byAgent},
		{"BASE/agent/to-safe", byAgent},
		{"relative", "by its full path"},
		{"by-none", "not on this machine"},
		{"gone", "gone is not a program"},
	} {
		command := strings.ReplaceAll(tt.command, "BASE", base)
		err := login.CheckProgram(strings.Fields(command), "relative:"+base+"/safe", []login.Writer{writer})
		if tt.reason == "" && err != nil {
			t.Errorf("CheckProgram(%s): error = %v; want none", tt.command, err)
		}
		if tt.reason != "" && (err == nil || !strings.Contains(err.Error(), tt.reason)) {
			t.Errorf("CheckProgram(%s): error = %v; want it to name %q", tt.command, err, tt.reason)
		}
		if isOpen := errors.As(err, new(*login.OpenProgramError)); isOpen != (tt.reason == byAgent) {
			t.Errorf("CheckProgram(%s): error = %v; an OpenProgramError: %v", tt.command, err, isOpen)
		}
	}
}
