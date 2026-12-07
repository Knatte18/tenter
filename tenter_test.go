package tenter

import (
	"regexp"
	"testing"
)

func TestVersionIsSemanticVersionWithoutLeadingV(t *testing.T) {
	semanticVersion := regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-(?:0|[1-9]\d*|\d*[a-zA-Z-][0-9a-zA-Z-]*)(?:\.(?:0|[1-9]\d*|\d*[a-zA-Z-][0-9a-zA-Z-]*))*)?$`)
	if !semanticVersion.MatchString(Version) {
		t.Errorf("Version = %q, want a semantic version without a leading v", Version)
	}
}
