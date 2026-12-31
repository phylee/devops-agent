package model

import (
	"bufio"
	"context"
	"devops-agent/internal/credential"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

type Usage struct {
	Input  int `json:"prompt_tokens"`
	Output int `json:"completion_tokens"`
}

func streamResponse(r io.Reader, emit func(string)) (chatResult, error) {
	scan := bufio.NewScanner(io.LimitReader(r, (8<<20)+1))
	scan.Buffer(nil, 1<<20)
	var result chatResult
	var content strings.Builder
	done := false
	for scan.Scan() {
		line := strings.TrimSpace(scan.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		body := strings.TrimSpace(line[5:])
		if body == "[DONE]" {
			done = true
			break
		}
		var part struct {
			Error   *struct{ Message string }
			Usage   *Usage
			Choices []struct {
				Index  int
				Finish string `json:"finish_reason"`
				Delta  struct {
					Content string
					Calls   []struct {
						Index    int
						ID       string
						Function struct{ Name, Arguments string }
					} `json:"tool_calls"`
				}
			}
		}
		if err := json.Unmarshal([]byte(body), &part); err != nil {
			return chatResult{}, err
		}
		if part.Error != nil {
			return chatResult{}, errors.New(credential.Redact(part.Error.Message))
		}
		if part.Usage != nil {
			result.Usage = *part.Usage
		}
		for _, ch := range part.Choices {
			if ch.Index != 0 {
				continue
			}
			if ch.Finish != "" {
				result.Finish = ch.Finish
			}
			if s := ch.Delta.Content; s != "" {
				content.WriteString(s)
				if emit != nil {
					emit(s)
				}
			}
			for _, d := range ch.Delta.Calls {
				if d.Index < 0 || d.Index >= 128 {
					return chatResult{}, errors.New("工具索引越界")
				}
				for len(result.ToolCalls) <= d.Index {
					result.ToolCalls = append(result.ToolCalls, ChatToolCall{Type: "function"})
				}
				c := &result.ToolCalls[d.Index]
				c.ID += d.ID
				c.Function.Name += d.Function.Name
				c.Function.Arguments += ToolCallArguments(d.Function.Arguments)
			}
		}
	}
	if scan.Err() != nil {
		return chatResult{}, scan.Err()
	}
	if !done && result.Finish == "" {
		return chatResult{}, io.ErrUnexpectedEOF
	}
	result.Content = content.String()
	return result, nil
}

// Remember only explicit protocol rejections for this provider/model in this process.
func (e *Service) Turn(ctx context.Context, s Settings, m []ChatMessage, tools []map[string]any, emit func(string)) (chatResult, error) {
	key := s.ModelID + "|" + s.Endpoint + "|" + s.Model
	_, off := e.noStream.Load(key)
	if off || len(tools) == 0 {
		emit = nil
	}
	r, err := e.request(ctx, s, m, tools, emit)
	var he *ModelHTTPError
	if emit != nil && errors.As(err, &he) && (he.Status == 400 || he.Status == 422 || he.Status == 501) && strings.Contains(strings.ToLower(he.Body), "stream") {
		e.noStream.Store(key, true)
		r, err = e.request(ctx, s, m, tools, nil)
	}
	if err == nil && (r.Finish == "length" || r.Finish == "content_filter") {
		return r, errors.New("模型输出未完成，已停止执行本次工具调用：" + r.Finish)
	}
	return r, err
}
