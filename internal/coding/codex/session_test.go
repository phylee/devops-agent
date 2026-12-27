package codex

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"devops-agent/internal/coding"
)

func pipeSession(t *testing.T) (*session, *json.Decoder) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close(); w.Close() })
	return &session{client: &client{in: w, messages: make(chan packet, 20)}, thread: "thread", turn: "turn"}, json.NewDecoder(r)
}

func TestApprovalAndChanges(t *testing.T) {
	s, out := pipeSession(t)
	send := func(method, id, params string) {
		s.messages <- packet{Method: method, ID: json.RawMessage(id), Params: json.RawMessage(params)}
	}
	send("item/commandExecution/requestApproval", "1", `{"threadId":"other","turnId":"turn","command":"ls"}`)
	send("item/commandExecution/requestApproval", "2", `{"threadId":"thread","turnId":"turn","command":"echo hello"}`)
	send("item/started", "", `{"threadId":"thread","turnId":"turn","item":{"type":"fileChange","id":"patch","changes":[{"path":"a","diff":"+abc"}]}}`)
	send("item/fileChange/requestApproval", "3", `{"threadId":"thread","turnId":"turn","itemId":"patch"}`)
	send("item/completed", "", `{"threadId":"thread","turnId":"turn","item":{"type":"fileChange","id":"patch","status":"completed","changes":[{"path":"a","diff":"+abc"}]}}`)
	send("item/completed", "", `{"threadId":"thread","turnId":"turn","item":{"type":"commandExecution","command":"echo hello","aggregatedOutput":"token=secret"}}`)
	send("turn/completed", "", `{"threadId":"thread","turn":{"id":"turn","status":"completed"}}`)
	count := 0
	result, err := s.consume(context.Background(), coding.Turn{Emit: func(coding.Event) error { return nil }, Approve: func(_ context.Context, a coding.Approval) bool {
		count++
		return strings.Contains(a.Detail, "+abc")
	}})
	if err != nil || count != 2 || len(result.Files) != 1 || len(result.Steps) != 2 || strings.Contains(result.Steps[1].Output, "secret") {
		t.Fatalf("%+v %v", result, err)
	}
	for i, want := range []string{"decline", "decline", "accept"} {
		var got struct {
			ID     int
			Result struct{ Decision string }
		}
		if err := out.Decode(&got); err != nil || got.ID != i+1 || got.Result.Decision != want {
			t.Fatal(got, err)
		}
	}
}

func TestCancelInterruptsOnlyCurrentTurn(t *testing.T) {
	s, out := pipeSession(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := s.Send(ctx, coding.Turn{Prompt: "hi", Emit: func(e coding.Event) error {
			if e.Delta != "" {
				cancel()
			}
			return nil
		}})
		done <- err
	}()
	s.messages <- packet{ID: json.RawMessage("1"), Result: json.RawMessage(`{"turn":{"id":"turn"}}`)}
	s.messages <- packet{Method: "item/agentMessage/delta", Params: json.RawMessage(`{"threadId":"thread","turnId":"turn","delta":"text"}`)}
	for _, method := range []string{"turn/start", "turn/interrupt"} {
		var req struct {
			Method string
			Params struct{ ThreadID, TurnID string }
		}
		if err := out.Decode(&req); err != nil || req.Method != method || req.Params.ThreadID != "thread" || method == "turn/interrupt" && req.Params.TurnID != "turn" {
			t.Fatal(req, err)
		}
	}
	s.messages <- packet{ID: json.RawMessage("2"), Result: json.RawMessage("{}")}
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
