// templates_test.go loads every template as a grants file and checks what each one carries.

package templates_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/tenter/internal/grants"
	"github.com/Knatte18/tenter/templates"
)

// gitReadOnly is the read_only section every template shares: the work directory's own git paths under forbid.
// It covers .git itself only where it is a file.
var gitReadOnly = map[string]grants.ReadOnlyPath{
	"git-file":            {Path: "${workdir}/.git", Missing: grants.MissingForbid, Type: grants.ReadOnlyTypeFile},
	"git-hooks":           {Path: "${workdir}/.git/hooks", Missing: grants.MissingForbid},
	"git-config":          {Path: "${workdir}/.git/config", Missing: grants.MissingForbid},
	"git-commondir":       {Path: "${workdir}/.git/commondir", Missing: grants.MissingForbid},
	"git-config-worktree": {Path: "${workdir}/.git/config.worktree", Missing: grants.MissingForbid},
	"git-worktrees":       {Path: "${workdir}/.git/worktrees", Missing: grants.MissingForbid},
	"git-modules":         {Path: "${workdir}/.git/modules", Missing: grants.MissingForbid},
	"git-bare-head":       {Path: "${workdir}/HEAD", Missing: grants.MissingForbid},
}

// withGitReadOnly answers entries with the entries of gitReadOnly added.
func withGitReadOnly(entries map[string]grants.ReadOnlyPath) map[string]grants.ReadOnlyPath {
	for name, entry := range gitReadOnly {
		entries[name] = entry
	}
	return entries
}

func TestEachTemplateLoadsWithWorkdirFilledAndCarriesItsRouteReadOnlyPathsAndEnvironment(t *testing.T) {
	t.Parallel()
	const home, work = "/home/u", "/work"
	stateDir := filepath.Join(home, ".local/state/tenter")
	tests := []struct {
		name         string
		wantReadOnly map[string]grants.ReadOnlyPath
		wantEnvSet   map[string]string
		// wantRoutes is the proxy's trusted routes, or nil for a template without a proxy.
		wantRoutes map[string]grants.TrustedRoute
	}{
		{
			name: "claude-code",
			wantReadOnly: withGitReadOnly(map[string]grants.ReadOnlyPath{
				"claude-login":    {Path: "~/.claude/.credentials.json", Missing: grants.MissingRefuse},
				"claude-settings": {Path: "~/.claude/settings.json", Missing: grants.MissingForbid},
				"workdir-claude":  {Path: "${workdir}/.claude", Missing: grants.MissingSkip},
			}),
			wantEnvSet: map[string]string{
				"CLAUDE_CONFIG_DIR":                        "~/.claude",
				"ANTHROPIC_BASE_URL":                       "http://127.0.0.1:3128/anthropic",
				"DISABLE_AUTOUPDATER":                      "1",
				"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1",
			},
			wantRoutes: map[string]grants.TrustedRoute{"anthropic": {
				Upstream: "api.anthropic.com",
				Headers:  []string{"Authorization", "anthropic-version", "anthropic-beta"},
				Allow:    []string{"POST /v1/messages", "POST /v1/messages/count_tokens"},
				DenyBody: []string{"mcp_servers", "tools[].type=web_fetch*", "tools[].type=web_search*"},
				AuthorizationTokens: []grants.TokenFile{
					{File: "~/.claude/.credentials.json", Field: "claudeAiOauth.accessToken"},
				},
			}},
		},
		{
			name: "codex",
			wantReadOnly: withGitReadOnly(map[string]grants.ReadOnlyPath{
				"codex-login":   {Path: "~/.codex/auth.json", Missing: grants.MissingRefuse},
				"codex-install": {Path: "~/.codex/packages", Missing: grants.MissingRefuse},
				"codex-config":  {Path: "~/.codex/config.toml", Missing: grants.MissingForbid},
			}),
			wantRoutes: map[string]grants.TrustedRoute{"chatgpt": {
				Upstream: "chatgpt.com",
				Headers:  []string{"Authorization", "chatgpt-account-id", "x-openai-internal-codex-responses-lite"},
				Allow:    []string{"GET /backend-api/codex/**", "POST /backend-api/codex/**"},
				AuthorizationTokens: []grants.TokenFile{
					{File: "~/.codex/auth.json", Field: "tokens.access_token"},
				},
			}},
		},
		{name: "minimal", wantReadOnly: withGitReadOnly(map[string]grants.ReadOnlyPath{})},
	}
	var names []string
	for _, tt := range tests {
		names = append(names, tt.name)
	}
	if diff := cmp.Diff(names, templates.Names()); diff != "" {
		t.Errorf("templates.Names() mismatch (-want +got):\n%s", diff)
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			content, found := templates.Lookup(tt.name)
			if !found {
				t.Fatalf("templates.Lookup(%q) found no template", tt.name)
			}

			policy, err := grants.ParsePolicy(tt.name+".yaml", content)
			if err != nil {
				t.Fatal(err)
			}
			filled, err := grants.FillPlaceholders(policy.Placeholders, nil, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}

			if _, isFilled := filled["workdir"]; len(filled) != 1 || !isFilled {
				t.Errorf("the placeholders filled %v; want workdir alone", filled)
			}
			if diff := cmp.Diff(tt.wantReadOnly, policy.ReadOnly); diff != "" {
				t.Errorf("the read_only section mismatch (-want +got):\n%s", diff)
			}
			wantGitCheck := map[string]grants.GitCheckEntry{"workdir": {Path: "${workdir}"}}
			if diff := cmp.Diff(wantGitCheck, policy.GitCheck); diff != "" {
				t.Errorf("the git_check section mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.wantEnvSet, policy.Env.Set); diff != "" {
				t.Errorf("env.set mismatch (-want +got):\n%s", diff)
			}
			places := grants.GrantPlaces{Home: home, Placeholders: map[string]string{"workdir": work}}
			for name, grant := range policy.Grants {
				path, err := grants.ExpandGrantPath(grant.Path, places)
				if err != nil {
					t.Fatal(err)
				}
				if path == stateDir || strings.HasPrefix(stateDir, path+"/") || strings.HasPrefix(path, stateDir+"/") {
					t.Errorf("the grant %s on %s reaches %s, where the proxy's events and daily state lie", name, path, stateDir)
				}
			}
			proxy := policy.Network.Proxy
			if tt.wantRoutes == nil {
				if proxy != nil {
					t.Errorf("the template sets a proxy; want none")
				}
				return
			}
			if diff := cmp.Diff(tt.wantRoutes, proxy.Trusted); diff != "" {
				t.Errorf("the trusted routes mismatch (-want +got):\n%s", diff)
			}
			budgets := proxy.Untrusted.Budgets
			unset := budgets.HostBytes == nil || budgets.SessionBytes == nil || budgets.NewHosts == nil ||
				budgets.DailyBytes == nil
			if proxy.Untrusted.Mode != grants.UntrustedModeLog || unset {
				t.Errorf("the untrusted section sets mode %s and the budgets %+v; want log with every budget set",
					proxy.Untrusted.Mode, budgets)
			}
			for _, path := range []string{proxy.Events, proxy.Untrusted.Daily.State} {
				expanded, err := grants.ExpandGrantPath(path, places)
				if err != nil {
					t.Fatal(err)
				}
				if !strings.HasPrefix(expanded, stateDir+"/") {
					t.Errorf("the proxy keeps %s; want it under %s", expanded, stateDir)
				}
			}
		})
	}
}
