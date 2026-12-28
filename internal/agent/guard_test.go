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
