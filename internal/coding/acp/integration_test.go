package acp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"devops-agent/internal/coding"
)

func TestInstalledAgents(t *testing.T) {
	if os.Getenv("DEVOPS_ACP_TEST") != "1" {
		t.Skip("opt-in installed adapters")
	}
	root, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "DevOps Agent")
	for _, r := range []Runtime{
		{ID: "claude", Command: "claude-agent-acp", dir: dir},
		{ID: "deepseek", Command: "dsh", Args: []string{"--profile", "acp"}, dir: dir},
	} {
		t.Run(r.ID, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
			defer cancel()
			info := r.Detect(ctx)
			if info.Problem != "" {
				t.Fatal(info.Problem)
			}
			t.Log(info.Version)
			dir, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			s, err := r.Open(ctx, coding.Options{Project: dir})
			if err != nil {
				t.Fatal(err)
			}
			t.Log("models:", len(s.(*session).models))
			if os.Getenv("DEVOPS_ACP_TURN") != "1" {
				s.Close()
				return
			}
			for i, prompt := range []string{"Reply only with LOCAL_OK. Do not use tools.", "Repeat your previous response exactly. Do not use tools."} {
				if i > 0 {
					s, err = r.Open(ctx, coding.Options{Project: dir, SessionID: s.(*session).id})
					if err != nil {
						t.Fatal(err)
					}
				}
				var stream strings.Builder
				res, err := s.Send(ctx, coding.Turn{Prompt: prompt, Emit: func(ev coding.Event) error { stream.WriteString(ev.Delta); return nil }})
				s.Close()
				if err != nil {
					t.Fatal(err)
				}
				// Claude may append a provider warning as a separate Markdown paragraph.
				answer, _, _ := strings.Cut(res.Text, "\n\n> **Warning:**")
				if strings.TrimSpace(answer) != "LOCAL_OK" || stream.String() != res.Text {
					t.Fatalf("unexpected reply (%d bytes)", len(res.Text))
				}
				t.Log("verified turn", i+1)
			}
		})
	}
}
