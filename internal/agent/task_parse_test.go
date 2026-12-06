package agent

import (
	"strings"
	"testing"
)

func TestParseActionExtractsObjectFromProse(t *testing.T) {
	raw := "好的，我先读取 README：\n```json\n{\"read\":\"README.md\"}\n```\n请稍等。"
	a, err := parseAction(raw)
	if err != nil || a.Read != "README.md" {
		t.Fatalf("parse fenced action: %+v %v", a, err)
	}
}

func TestParseActionRepairsRawNewlinesInWriteContent(t *testing.T) {
	raw := "{\"write\":{\"path\":\"README.md\",\"content\":\"第一行\n第二行\n第三行\"}}"
	a, err := parseAction(raw)
	if err != nil || a.Write == nil || a.Write.Content != "第一行\n第二行\n第三行" {
		t.Fatalf("parse multiline content: %+v %v", a, err)
	}
}

func TestParseActionAcceptsStringArguments(t *testing.T) {
	raw := `{"tool":{"server":"s","tool":"t","arguments":"{\"path\":\"README.md\"}"}}`
	a, err := parseAction(raw)
	if err != nil || a.Tool == nil || a.Tool.Arguments["path"] != "README.md" {
		t.Fatalf("parse string arguments: %+v %v", a, err)
	}
}

func TestParseActionReportsIncompletePayload(t *testing.T) {
	_, err := parseAction(`{"write":{"path":"README.md","content":"abc`)
	if err == nil || !strings.Contains(err.Error(), "不完整") {
		t.Fatalf("expected incomplete error, got %v", err)
	}
}

func TestParseActionReportsInvalidPayloadWithSnippet(t *testing.T) {
	_, err := parseAction(`{"read": }`)
	if err == nil || !strings.Contains(err.Error(), "无法解析") || !strings.Contains(err.Error(), "原文片段") {
		t.Fatalf("expected parse error with snippet, got %v", err)
	}
}
