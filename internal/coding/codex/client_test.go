package codex

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"devops-agent/internal/coding"
)

func TestInstalledCodex(t *testing.T) {
	if os.Getenv("DEVOPS_CODEX_TEST") != "1" {
		t.Skip("opt-in Codex integration")
	}
	info := (Runtime{}).Detect(context.Background())
	t.Log(info.Version, info.Account, len(info.Models))
	if info.Problem != "" {
		t.Fatal(info.Problem)
	}
}

func TestRealConversation(t *testing.T) {
	if os.Getenv("DEVOPS_CODEX_TURN") != "1" {
		t.Skip("opt-in real inference")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Second)
	defer cancel()
	opts := coding.Options{Project: dir}
	for _, prompt := range []string{"Reply only with the exact string LOCAL_OK. Do not use tools.", "Repeat your previous response exactly. Do not use tools."} {
		session, err := (Runtime{}).Open(ctx, opts)
		if err != nil {
			t.Fatal(err)
		}
		deltas := 0
		res, err := session.Send(ctx, coding.Turn{Prompt: prompt, Emit: func(e coding.Event) error {
			if e.SessionID != "" {
				opts.SessionID = e.SessionID
			}
			if e.Delta != "" {
				deltas++
			}
			return nil
		}})
		session.Close()
		if err != nil {
			t.Fatal(err)
		}
		if strings.TrimSpace(res.Text) != "LOCAL_OK" || deltas == 0 {
			t.Fatalf("unexpected response, deltas=%d", deltas)
		}
		t.Log("verified turn", deltas)
	}
}
