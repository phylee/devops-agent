package builtin

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestCommand(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PRIVATE_API_KEY", "secret")
	c := Command{Argv: []string{"/usr/bin/env"}}
	seen := false
	s, err := c.Run(t.Context(), dir, func(s string) { seen = true })
	if !seen || err != nil || strings.Contains(s, "PRIVATE_API_KEY") || !strings.HasPrefix(s, "exit 0") {
		t.Fatal(s, err)
	}
	ctx, stop := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer stop()
	c.Argv = []string{"/bin/sleep", "5"}
	if _, err = c.Run(ctx, dir, nil); err != context.DeadlineExceeded {
		t.Fatal(err)
	}
}
