package agent

import (
	llm "devops-agent/internal/model"
	"testing"
)

func TestActionGuard(t *testing.T) {
	calls := []llm.ChatToolCall{{ID: "x"}, {}, {ID: "x"}}
	normalizeCalls(calls, 1)
	if calls[1].ID == "" || calls[2].ID == "x" {
		t.Fatal(calls)
	}
	for _, s := range []string{`{"edit":{"find":"x"}}`, `{"write":{"content":null}}`, `example {"delete":"a"}`, `{"read":"x","delete":"x"}`} {
		if _, err := strictAction(s); err == nil {
			t.Fatal(s)
		}
	}
}
func TestModesBlockMutations(t *testing.T) {
	e := engine(t)
	for _, mode := range []string{"plan", "read"} {
		for _, a := range []agentAction{{Delete: "x"}, {Write: &localWrite{Path: "x"}}, {Tool: &toolRequest{}}} {
			if e.authorize(t.Context(), &Task{Request: Request{Mode: mode}}, nil, a) == "" {
				t.Fatal(mode)
			}
		}
	}
}
