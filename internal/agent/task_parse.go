package agent

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"devops-agent/internal/credential"
	"devops-agent/internal/textutil"
	"devops-agent/internal/workspace"
)

type toolArguments map[string]any

// UnmarshalJSON 兼容 arguments 为对象或 JSON 字符串两种写法。
func (a *toolArguments) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || bytes.Equal(b, []byte("null")) {
		*a = nil
		return nil
	}
	if b[0] == '"' {
		var text string
		if err := json.Unmarshal(b, &text); err != nil {
			return err
		}
		text = strings.TrimSpace(text)
		if text == "" {
			*a = nil
			return nil
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(text), &m); err != nil {
			return fmt.Errorf("arguments 需要 JSON 对象，收到字符串: %w", err)
		}
		*a = m
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return fmt.Errorf("arguments 需要 JSON 对象: %w", err)
	}
	*a = m
	return nil
}

type toolRequest struct {
	Server    string        `json:"server"`
	Tool      string        `json:"tool"`
	Arguments toolArguments `json:"arguments"`
}

type localWrite struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

type treeRequest struct {
	Path  string `json:"path"`
	Depth int    `json:"depth"`
}

type agentAction struct {
	Op                 string          `json:"-"`
	Args               json.RawMessage `json:"-"`
	StartLine, EndLine int
	Query              *workspace.Query
	Patch              []workspace.LocalEdit
	Reply              string               `json:"reply"`
	Tree               *treeRequest         `json:"tree"`
	Edit               *workspace.LocalEdit `json:"edit"`
	List               string               `json:"list"`
	Read               string               `json:"read"`
	Search             string               `json:"search"`
	Write              *localWrite          `json:"write"`
	Delete             string               `json:"delete"`
	Skill              string               `json:"skill"`
	Tool               *toolRequest         `json:"tool"`
}

func parseAction(content string) (agentAction, error) {
	raw := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(content), "\ufeff"))
	var lastErr error
	var bad string
	for offset := 0; offset < len(raw); {
		i := strings.IndexByte(raw[offset:], '{')
		if i < 0 {
			break
		}
		start := offset + i
		obj, ok := balancedObject(raw[start:])
		if !ok {
			break
		}
		for _, candidate := range []string{obj, repairJSON(obj)} {
			var a agentAction
			if err := json.Unmarshal([]byte(candidate), &a); err == nil {
				return a, nil
			} else if lastErr == nil {
				lastErr, bad = err, obj
			}
		}
		offset = start + 1
	}
	if lastErr != nil {
		return agentAction{}, fmt.Errorf("模型返回的 JSON 无法解析：%v；原文片段：%s", lastErr, textutil.CutText(credential.Redact(bad), 500))
	}
	if strings.Contains(raw, "{") {
		return agentAction{}, errors.New("模型返回的 JSON 不完整；原文片段：" + textutil.CutText(credential.Redact(raw), 500))
	}
	return agentAction{}, errors.New("模型没有返回 JSON 对象；原文片段：" + textutil.CutText(credential.Redact(raw), 500))
}

// balancedObject 从 start 处的 { 起提取成对的 JSON 对象，字符串内的括号不参与配对。
func balancedObject(s string) (string, bool) {
	depth := 0
	inString, escaped := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inString {
			if escaped {
				escaped = false
				continue
			}
			if c == '\\' {
				escaped = true
				continue
			}
			if c == '"' {
				inString = false
			}
			continue
		}
		switch c {
		case '"':
			inString = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return s[:i+1], true
			}
			if depth < 0 {
				return "", false
			}
		}
	}
	return "", false
}

// repairJSON 把字符串值里未转义的换行、制表符和控制字符转成合法转义，
// 兼容模型直接输出多行文件内容的情况。
func repairJSON(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	inString, escaped := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !inString {
			if c == '"' {
				inString = true
			}
			b.WriteByte(c)
			continue
		}
		if escaped {
			escaped = false
			b.WriteByte(c)
			continue
		}
		switch c {
		case '\\':
			escaped = true
			b.WriteByte(c)
		case '"':
			inString = false
			b.WriteByte(c)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if c < 0x20 {
				fmt.Fprintf(&b, `\u%04x`, c)
			} else {
				b.WriteByte(c)
			}
		}
	}
	return b.String()
}
