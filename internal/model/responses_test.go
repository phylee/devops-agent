package model

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestResponsesProtocol(t *testing.T) {
	e := Service{Dir: t.TempDir()}
	const endpoint = "https://example.org"
	if err := e.ConfigureProtocolProvider("", endpoint, "key", []string{"test"}, "test", "test", "openai-responses", ProviderNetwork{}); err != nil {
		t.Fatal(err)
	}
	ps, err := e.ModelProviders()
	if err != nil || len(ps) != 1 || ps[0].Protocol != "openai-responses" {
		t.Fatal(ps, err)
	}
	s, err := e.Settings()
	if err != nil {
		t.Fatal(err)
	}
	old := http.DefaultTransport
	defer func() { http.DefaultTransport = old }()
	calls := 0
	http.DefaultTransport = protocolTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.Path != "/v1/responses" || req.Header.Get("Authorization") != "Bearer key" {
			t.Error(req.URL.Path)
		}
		var p struct {
			Input, Tools  []map[string]any
			Messages      json.RawMessage
			Stream, Store bool
		}
		if err := json.NewDecoder(req.Body).Decode(&p); err != nil {
			t.Fatal(err)
		}
		if p.Store || p.Messages != nil || len(p.Tools) != 1 || p.Tools[0]["name"] != "read" || p.Tools[0]["function"] != nil {
			t.Fatal(p)
		}
		h := http.Header{}
		body := `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"done"}]}]}`
		if calls == 1 {
			if !p.Stream || len(p.Input) != 1 || p.Input[0]["role"] != "user" {
				t.Fatal(p)
			}
			h.Set("Content-Type", "text/event-stream")
			body = `data: {"type":"response.output_text.delta","delta":"hi"}
data: {"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":7,"output_tokens":4},"output":[{"type":"reasoning","encrypted_content":"opaque","summary":[]},{"type":"message","content":[{"type":"output_text","text":"hi"}]},{"type":"function_call","id":"fc_1","call_id":"call_1","name":"read","arguments":"{}"}]}}
`
		} else if len(p.Input) != 5 || p.Input[1]["encrypted_content"] != "opaque" || p.Input[3]["call_id"] != "call_1" || p.Input[4]["type"] != "function_call_output" || p.Input[4]["call_id"] != "call_1" {
			t.Fatal(p)
		}
		return &http.Response{StatusCode: 200, Header: h, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	msgs := []ChatMessage{{Role: "user", Content: "read"}}
	tools := []map[string]any{{"function": map[string]any{"name": "read", "description": "read", "parameters": map[string]any{"type": "object"}}}}
	var seen string
	r, err := e.Turn(context.Background(), s, msgs, tools, func(s string) { seen += s })
	if err != nil || seen != "hi" || r.Content != seen || len(r.ToolCalls) != 1 || r.Usage != (Usage{7, 4}) {
		t.Fatal(r, err)
	}
	msgs = append(msgs, ChatMessage{Role: "assistant", Content: r.Content, Reasoning: r.Reasoning, ToolCalls: r.ToolCalls}, ChatMessage{Role: "tool", ToolCallID: r.ToolCalls[0].ID, Content: "result"})
	r, err = e.ChatWithTools(context.Background(), s, msgs, tools)
	if err != nil || r.Content != "done" || calls != 2 {
		t.Fatal(r, err)
	}
}

func TestResponsesRejectPartialToolCalls(t *testing.T) {
	for _, end := range []string{"", "[DONE]", `{"type":"response.incomplete"}`, `{"type":"response.failed"}`, `{"type":"error","message":"bad"}`} {
		data := `data: {"type":"response.function_call_arguments.delta","delta":"{"}
`
		if end != "" {
			data += "data: " + end
		}
		if r, err := responsesStream(strings.NewReader(data), nil); err == nil || len(r.ToolCalls) != 0 {
			t.Fatal(r, err)
		}
	}
}
