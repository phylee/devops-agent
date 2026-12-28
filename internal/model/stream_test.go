package model

import (
	"strings"
	"testing"
)

func TestStream(t *testing.T) {
	data := `data: {"choices":[{"delta":{"content":"进度","tool_calls":[{"index":0,"id":"c","function":{"name":"read","arguments":"{"}}]}}]}
data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"}"}}]}}]}
data: {"usage":{"prompt_tokens":18,"completion_tokens":4},"choices":[]}
`
	var seen string
	r, err := streamResponse(strings.NewReader(data+"data: [DONE]\n"), func(s string) { seen += s })
	if err != nil || seen != "进度" || r.Usage.Input != 18 || r.ToolCalls[0].Function.Arguments != "{}" {
		t.Fatal(r, err)
	}
	if _, err = streamResponse(strings.NewReader(data), nil); err == nil {
		t.Fatal("accepted partial SSE")
	}
}
