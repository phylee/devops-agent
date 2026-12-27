package codex

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"devops-agent/internal/coding"
)

// Exercise the installed CLI and its on-disk threads without remote inference.
func TestLocalServer(t *testing.T) {
	if os.Getenv("DEVOPS_CODEX_LOCAL") != "1" {
		t.Skip("requires installed Codex")
	}
	var stall atomic.Bool
	started := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/responses") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if stall.Load() {
			w.WriteHeader(200)
			w.(http.Flusher).Flush()
			select {
			case started <- struct{}{}:
			default:
			}
			select {
			case <-r.Context().Done():
			case <-time.After(6 * time.Second):
			}
			return
		}
		for _, ev := range []string{
			`{"type":"response.created","response":{"id":"r1"}}`,
			`{"type":"response.output_item.added","item":{"type":"message","id":"m","role":"assistant","content":[]}}`,
			`{"type":"response.output_text.delta","item_id":"m","delta":"LOCAL_OK","output_index":0,"content_index":0}`,
			`{"type":"response.output_item.done","item":{"type":"message","id":"m","role":"assistant","content":[{"type":"output_text","text":"LOCAL_OK"}]}}`,
			`{"type":"response.completed","response":{"id":"r1","status":"completed"}}`,
		} {
			fmt.Fprintf(w, "data: %s\n\n", ev)
		}
	}))
	defer srv.Close()
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("CODEX_API_KEY", "")
	cfg := fmt.Sprintf(`model_provider = "fixture"
model = "gpt-5.4"
[model_providers.fixture]
name="Local Fixture"
base_url="%s/v1"
wire_api="responses"
`, srv.URL)
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	o := coding.Options{Project: dir}
	for range 2 {
		s, err := (Runtime{}).Open(ctx, o)
		if err != nil {
			t.Fatal(err)
		}
		var stream strings.Builder
		r, err := s.Send(ctx, coding.Turn{Prompt: "test", Emit: func(e coding.Event) error {
			if e.SessionID != "" {
				o.SessionID = e.SessionID
			}
			stream.WriteString(e.Delta)
			return nil
		}})
		s.Close()
		if err != nil {
			t.Fatal(err)
		}
		if r.Text != "LOCAL_OK" || stream.String() != "LOCAL_OK" || o.SessionID == "" {
			t.Fatalf("%+v %s", r, stream.String())
		}
	}

	stall.Store(true)
	s, err := (Runtime{}).Open(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	turn, interrupt := context.WithCancel(ctx)
	defer interrupt()
	done := make(chan error, 1)
	go func() {
		_, err := s.Send(turn, coding.Turn{Prompt: "cancel", Emit: func(coding.Event) error { return nil }})
		done <- err
	}()
	select {
	case <-started:
		interrupt()
	case err := <-done:
		t.Fatalf("exited before cancel: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("interrupt stalled")
	}
}
