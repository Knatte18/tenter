// config_test.go covers the parser of git's config syntax through the paths a config file's keys name.

package gitcheck

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestReadConfigPathsAnswersThePathsAConfigFilesKeysName(t *testing.T) {
	t.Parallel()
	homes := homeDirectories{home: "/home/me", lookup: func(name string) (string, error) {
		if name == "bob" {
			return "/home/bob", nil
		}
		return "", errors.New("unknown user " + name)
	}}
	type paths struct {
		Includes, HooksPaths []string
	}
	tests := []struct {
		name    string
		content string
		want    paths
		wantErr string
	}{
		{
			name:    "AQuotedValueKeepsItsSpaceAndCommentCharacters",
			content: "[include]\n\tpath = \" a b ;c#d \" # comment\n",
			want:    paths{Includes: []string{"/repo/.git/ a b ;c#d "}},
		},
		{
			name:    "EscapesStandForTheirCharacters",
			content: `[core]` + "\n\t" + `hooksPath = "a\tb\nc\bd\"e\\f"` + "\n",
			want:    paths{HooksPaths: []string{"a\tb\nc\bd\"e\\f"}},
		},
		{
			name:    "CommentsAreSkippedOnTheirOwnLinesAfterAHeaderAndAfterAValue",
			content: "# c\n; c\n[core] ; c\n\thooksPath = h # c\n",
			want:    paths{HooksPaths: []string{"h"}},
		},
		{
			name:    "ATrailingBackslashContinuesAValueOnTheNextLine",
			content: "[core]\n\thooksPath = ho\\\n oks\n",
			want:    paths{HooksPaths: []string{"ho oks"}},
		},
		{
			name:    "SectionsAndNamesMatchInAnyCaseAndAVariableMayFollowItsHeader",
			content: "[Core] HooksPath = h\n[includeIf \"gitdir:/X/\"]\n\tPath = a\n[include.sub]\n\tpath = not-followed\n",
			want:    paths{Includes: []string{"/repo/.git/a"}, HooksPaths: []string{"h"}},
		},
		{
			name:    "ATildeExpandsToTheHomeOrAUsersHome",
			content: "[include]\n\tpath = ~/inc\n\tpath = ~bob/inc\n[core]\n\thooksPath = ~/hooks\n",
			want:    paths{Includes: []string{"/home/me/inc", "/home/bob/inc"}, HooksPaths: []string{"/home/me/hooks"}},
		},
		{
			name:    "AnOptionalIncludeNamesBothFilesAndAnOptionalHooksPathItsStrippedDirectory",
			content: "[include]\n\tpath = :(optional)inc\n[core]\n\thooksPath = :(optional)h\n",
			want:    paths{Includes: []string{"/repo/.git/:(optional)inc", "/repo/.git/inc"}, HooksPaths: []string{"h"}},
		},
		{
			name:    "ADotPrefixPathIsRelativeAndAPrefixPathIsSkipped",
			content: "[include]\n\tpath = ./%(prefix)/inc\n\tpath = %(prefix)/inc\n[core]\n\thooksPath = %(prefix)/h\n",
			want:    paths{Includes: []string{"/repo/.git/%(prefix)/inc"}},
		},
		{
			name:    "ABareOrEmptyPathNamesNothing",
			content: "[include]\n\tpath\n\tpath =\n",
		},
		{
			name: "APathAsLongAsTheKernelsLimitNamesNothing",
			content: "[include]\n\tpath = " + strings.Repeat("a", 4096) + "\n" +
				"[core]\n\thooksPath = " + strings.Repeat("a", 4096) + "\n",
		},
		{
			name:    "AByteOrderMarkAndCRLFLineEndsAreRead",
			content: "\xef\xbb\xbf[core]\r\n\thooksPath = h\r\n",
			want:    paths{HooksPaths: []string{"h"}},
		},
		{
			name:    "AnUnknownUserFails",
			content: "[include]\n\tpath = ~nobody/inc\n",
			wantErr: "expand include.path = ~nobody/inc: unknown user nobody",
		},
		{
			name:    "AnUnclosedSectionHeaderFails",
			content: "[core\n",
			wantErr: "line 1: a section header is not closed",
		},
		{
			name:    "AnUnquotedSubsectionFails",
			content: "[includeIf gitdir]\n",
			wantErr: "line 1: a subsection is not quoted",
		},
		{
			name:    "AnUnclosedQuoteFails",
			content: "[core]\n\thooksPath = \"h\n",
			wantErr: "line 2: a quoted value is not closed",
		},
		{
			name:    "AnUnknownEscapeFails",
			content: "[core]\n\thooksPath = h\\q\n",
			wantErr: `line 2: a value holds the unknown escape \q`,
		},
		{
			name:    "AVariableBeforeAnySectionFails",
			content: "path = x\n",
			wantErr: "line 1: a variable lies before any section header",
		},
		{
			name:    "ABareNameFollowedByACommentFails",
			content: "[core]\n\tbare # c\n",
			wantErr: "line 2: the variable bare is followed by '#', not =",
		},
		{
			name:    "AVariableOpeningWithADigitFails",
			content: "[core]\n\t1x = y\n",
			wantErr: "line 2: '1' opens no section, variable or comment",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			found, err := readConfigPaths([]byte(tt.content), "/repo/.git", homes)

			if got := errorText(err); got != tt.wantErr {
				t.Fatalf("readConfigPaths() error = %q; want %q", got, tt.wantErr)
			}
			got := paths{Includes: found.includes, HooksPaths: found.hooksPaths}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("readConfigPaths() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// errorText answers err's text, or empty for nil.
func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
