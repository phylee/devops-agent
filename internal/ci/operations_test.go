package ci

import (
	"testing"
)

func TestCIScopes(t *testing.T) {
	for _, s := range []string{"https://github.com/other/repo/actions/runs/4", "-1", "0"} {
		if _, err := parseRun("team/project", s); err == nil {
			t.Fatalf("unexpected run %q", s)
		}
	}
}
