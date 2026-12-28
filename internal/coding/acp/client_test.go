package acp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"devops-agent/internal/coding"
)

// Use the test executable as a real stdio peer, including nested permission RPC.
func TestPeer(t *testing.T) {
	if len(os.Args) < 2 || os.Args[len(os.Args)-1] != "acp-peer" {
		return
	}
	dec, enc := json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout)
	defer os.Exit(0)
	for {
		var p packet
		if dec.Decode(&p) != nil {
			return
		}
		var result any = obj{}
		switch p.Method {
		case "initialize":
			caps := obj{"loadSession": true}
			if os.Args[len(os.Args)-2] == "resume" {
				caps["sessionCapabilities"] = obj{"resume": obj{}}
			}
			result = obj{"protocolVersion": 1, "agentCapabilities": caps}
		case "session/new", "session/load", "session/resume":
			if p.Method != "session/new" && p.Method != "session/"+os.Args[len(os.Args)-2] {
				return
			}
			if p.Method == "session/load" {
				enc.Encode(obj{"method": "session/update", "params": obj{"sessionId": "a", "update": obj{"sessionUpdate": "agent_message_chunk", "content": obj{"type": "text", "text": "old"}}}})
			}
			result = obj{"sessionId": "a", "configOptions": []obj{{"category": "model", "type": "select", "id": "m", "options": []obj{{"value": "mini"}}}}}
		case "session/set_config_option":
			if !strings.Contains(string(p.Params), `"value":"mini"`) {
				return
			}
		case "session/prompt":
			enc.Encode(obj{"method": "session/request_permission", "id": "ask", "params": obj{"sessionId": "a", "toolCall": obj{"title": "read"}, "options": []obj{{"kind": "allow_always", "optionId": "always"}, {"kind": "allow_once", "optionId": "once"}}}})
			var response packet
			if dec.Decode(&response) != nil || string(response.ID) != `"ask"` || !strings.Contains(string(response.Result), `"optionId":"once"`) {
				return
			}
			for _, u := range []obj{
				{"sessionUpdate": "tool_call", "toolCallId": "1", "kind": "edit", "title": "write", "status": "pending"},
				{"sessionUpdate": "tool_call_update", "toolCallId": "1", "status": "completed", "content": []obj{{"type": "diff", "path": "a.go", "newText": "token=hidden"}}},
				{"sessionUpdate": "agent_message_chunk", "content": obj{"type": "text", "text": "reply"}},
			} {
				enc.Encode(obj{"method": "session/update", "params": obj{"sessionId": "a", "update": u}})
			}
			result = obj{"stopReason": "end_turn"}
		default:
			return
		}
		enc.Encode(obj{"jsonrpc": "2.0", "id": p.ID, "result": result})
	}
}

func TestACPConversation(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"load", "resume"} {
		t.Run(mode, func(t *testing.T) {
			r := Runtime{Command: exe, Args: []string{"-test.run=^TestPeer$", "--", mode, "acp-peer"}}
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			opts := coding.Options{Project: t.TempDir(), Model: "mini"}
			for range 2 {
				s, err := r.Open(ctx, opts)
				if err != nil {
					t.Fatal(err)
				}
				var text string
				res, err := s.Send(ctx, coding.Turn{Prompt: "test", Approve: func(context.Context, coding.Approval) bool { return true }, Emit: func(e coding.Event) error {
					if e.SessionID != "" {
						opts.SessionID = e.SessionID
						if len(e.Models) != 1 {
							return fmt.Errorf("missing models")
						}
					}
					text += e.Delta
					return nil
				}})
				s.Close()
				if err != nil || opts.SessionID != "a" || text != "reply" || res.Text != text || len(res.Steps) != 1 || res.Steps[0].Target != "write" || strings.Contains(res.Steps[0].Output, "hidden") || len(res.Files) != 1 {
					t.Fatalf("%+v %v", res, err)
				}
			}
		})
	}
}
func TestCustomConfig(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "config"), 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config/acp.json")
	for _, command := range []string{"./local", "/opt/my agent"} {
		if err := os.WriteFile(path, []byte(fmt.Sprintf(`[{"id":"demo","name":"Demo","command":%q,"args":["--acp"]}]`, command)), 0600); err != nil {
			t.Fatal(err)
		}
		list, err := Load(dir)
		if filepath.IsAbs(command) {
			if err != nil || len(list) != 3 || list[2].ID != "acp:demo" {
				t.Fatal(list, err)
			}
		} else if err == nil || len(list) != 2 {
			t.Fatal(list, err)
		}
	}
}

func TestCancelAndRejectPersistentPermission(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	_ = r.SetReadDeadline(time.Now().Add(3 * time.Second))
	c := &client{in: w, packets: make(chan packet, 2)}
	s := &session{client: c, id: "active"}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	denied := packet{Method: "session/request_permission", ID: json.RawMessage("99"), Params: json.RawMessage(`{"sessionId":"active","toolCall":{"title":"write"},"options":[{"kind":"allow_always","optionId":"all"}]}`)}
	c.packets <- denied
	c.packets <- packet{Method: "session/update", Params: json.RawMessage(`{"sessionId":"active","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"hello"}}}`)}
	_, err = s.Send(ctx, coding.Turn{Prompt: "test", Emit: func(ev coding.Event) error {
		if ev.Delta != "" {
			cancel()
		}
		return nil
	}, Approve: func(context.Context, coding.Approval) bool { t.Fatal("persistent permission offered"); return true }})
	if err != context.Canceled {
		t.Fatal(err)
	}
	dec := json.NewDecoder(r)
	for _, want := range []string{"session/prompt", `"outcome":"cancelled"`, "session/cancel"} {
		var msg json.RawMessage
		if err := dec.Decode(&msg); err != nil || !strings.Contains(string(msg), want) {
			t.Fatalf("%s %v", msg, err)
		}
	}
}
