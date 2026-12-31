package model

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

type protocolTransport func(*http.Request) (*http.Response, error)

func (f protocolTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestProviderProtocol(t *testing.T) {
	e := Service{Dir: t.TempDir()}
	const endpoint = "https://example.org"
	for _, p := range []string{"", "anthropic"} {
		if err := e.ConfigureProtocolProvider("", endpoint, "key", []string{"test"}, "test", "test", p, ProviderNetwork{}); err != nil {
			t.Fatal(err)
		}
	}
	ps, err := e.ModelProviders()
	if err != nil || len(ps) != 2 || ps[0].Protocol != "openai" || ps[1].Protocol != "anthropic" {
		t.Fatal(ps, err)
	}
	old := http.DefaultTransport
	defer func() { http.DefaultTransport = old }()
	http.DefaultTransport = protocolTransport(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("x-api-key") != "key" || r.Header.Get("anthropic-version") != "2023-06-01" || r.Header.Get("Authorization") != "" {
			t.Error("incorrect auth")
		}
		var body string
		switch r.URL.Path {
		case "/v1/models":
			body = `{"data":[{"id":"test"}]}`
		case "/v1/messages":
			b, _ := io.ReadAll(r.Body)
			for _, part := range []string{`"system":"sys"`, `"type":"tool_result"`, `"input_schema"`, `"input":{"a":1}`} {
				if !strings.Contains(string(b), part) {
					t.Error(string(b), part)
				}
			}
			body = `{"content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":3,"output_tokens":1},"stop_reason":"end_turn"}`
		default:
			t.Error(r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	ids, err := e.ModelList(endpoint, ps[1].ID, "")
	if err != nil || len(ids) != 1 || ids[0] != "test" {
		t.Fatal(ids, err)
	}
	s, err := e.Settings()
	if err != nil {
		t.Fatal(err)
	}
	c := ChatToolCall{ID: "x"}
	c.Function.Name = "read"
	c.Function.Arguments = `{"a":1}`
	messages := []ChatMessage{{Role: "system", Content: "sys"}, {Role: "user", Content: "hi"}, {Role: "assistant", ToolCalls: []ChatToolCall{c}}, {Role: "tool", ToolCallID: "x", Content: "done"}}
	tools := []map[string]any{{"function": map[string]any{"name": "read", "description": "read", "parameters": map[string]any{"type": "object"}}}}
	r, err := e.ChatWithTools(context.Background(), s, messages, tools)
	if err != nil || r.Content != "ok" || r.Usage.Input != 3 {
		t.Fatal(r, err)
	}
}

func TestAnthropicStream(t *testing.T) {
	data := `data: {"type":"message_start","message":{"usage":{"input_tokens":12}}}
data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hi"}}
data: {"type":"content_block_stop","index":0}
data: {"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"c","name":"read","input":{}}}
data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"n\":"}}
data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"1}"}}
data: {"type":"content_block_stop","index":1}
data: {"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":6}}
`
	var seen string
	r, err := anthropicStream(strings.NewReader(data+`data: {"type":"message_stop"}`), func(s string) { seen += s })
	if err != nil || seen != "hi" || r.Content != seen || r.Usage != (Usage{12, 6}) || len(r.ToolCalls) != 1 || r.ToolCalls[0].Function.Arguments != `{"n":1}` {
		t.Fatal(r, err)
	}
	if _, err = anthropicStream(strings.NewReader(data), nil); err == nil {
		t.Fatal("accepted truncated stream")
	}
}
