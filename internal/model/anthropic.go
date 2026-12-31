package model

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"devops-agent/internal/credential"
)

func anthropicPayload(model string, messages []ChatMessage, tools []map[string]any, stream bool) (map[string]any, error) {
	type block = map[string]any
	type message struct {
		Role    string  `json:"role"`
		Content []block `json:"content"`
	}
	var system []string
	var turns []message
	for _, m := range messages {
		if m.Role == "system" {
			system = append(system, m.Content)
			continue
		}
		role := m.Role
		var blocks []block
		if role == "tool" {
			role = "user"
			blocks = append(blocks, block{"type": "tool_result", "tool_use_id": m.ToolCallID, "content": m.Content})
		} else {
			if m.Content != "" {
				blocks = append(blocks, block{"type": "text", "text": m.Content})
			}
			for _, c := range m.ToolCalls {
				args := string(c.Function.Arguments)
				if args == "" {
					args = "{}"
				}
				if !json.Valid([]byte(args)) {
					return nil, errors.New("工具参数不是有效的 JSON")
				}
				blocks = append(blocks, block{"type": "tool_use", "id": c.ID, "name": c.Function.Name, "input": json.RawMessage(args)})
			}
		}
		if len(blocks) == 0 {
			continue
		}
		// 同一轮并行调用的结果必须一起回传。
		if n := len(turns); n > 0 && turns[n-1].Role == role {
			turns[n-1].Content = append(turns[n-1].Content, blocks...)
		} else {
			turns = append(turns, message{role, blocks})
		}
	}
	payload := map[string]any{"model": model, "messages": turns, "max_tokens": 4096, "stream": stream}
	if len(system) > 0 {
		payload["system"] = strings.Join(system, "\n\n")
	}
	if len(tools) > 0 {
		defs := make([]block, 0, len(tools))
		for _, tool := range tools {
			f, ok := tool["function"].(map[string]any)
			if !ok {
				return nil, errors.New("工具定义格式错误")
			}
			defs = append(defs, block{"name": f["name"], "description": f["description"], "input_schema": f["parameters"]})
		}
		payload["tools"] = defs
	}
	return payload, nil
}

type anthropicBlock struct {
	Type, Text, ID, Name string
	Input                json.RawMessage
}
type anthropicMessage struct {
	Content []anthropicBlock
	Stop    string `json:"stop_reason"`
	Usage   struct {
		Input  int `json:"input_tokens"`
		Output int `json:"output_tokens"`
	}
}

func (m anthropicMessage) result() (chatResult, error) {
	r := chatResult{Finish: m.Stop, Usage: Usage{Input: m.Usage.Input, Output: m.Usage.Output}}
	switch m.Stop {
	case "max_tokens", "model_context_window_exceeded":
		r.Finish = "length"
	case "refusal":
		r.Finish = "content_filter"
	}
	var text strings.Builder
	for _, b := range m.Content {
		switch b.Type {
		case "text":
			text.WriteString(b.Text)
		case "tool_use":
			if b.ID == "" || b.Name == "" || !json.Valid(b.Input) {
				return chatResult{}, errors.New("模型返回的工具调用不完整")
			}
			c := ChatToolCall{Type: "function", ID: b.ID}
			c.Function.Name = b.Name
			c.Function.Arguments = ToolCallArguments(b.Input)
			r.ToolCalls = append(r.ToolCalls, c)
		}
	}
	r.Content = text.String()
	if r.Content == "" && len(r.ToolCalls) == 0 && r.Finish != "content_filter" {
		return chatResult{}, errors.New("模型无响应内容")
	}
	return r, nil
}

func anthropicResponse(body []byte) (chatResult, error) {
	var m anthropicMessage
	if err := json.Unmarshal(body, &m); err != nil {
		return chatResult{}, err
	}
	return m.result()
}

func anthropicStream(body io.Reader, emit func(string)) (chatResult, error) {
	scan := bufio.NewScanner(io.LimitReader(body, 8<<20))
	scan.Buffer(nil, 1<<20)
	var m anthropicMessage
	var text, args strings.Builder
	for scan.Scan() {
		line := strings.TrimSpace(scan.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		var event struct {
			Type    string
			Index   int
			Message anthropicMessage
			Block   anthropicBlock `json:"content_block"`
			Delta   struct {
				Type, Text string
				JSON       string `json:"partial_json"`
				Stop       string `json:"stop_reason"`
			}
			Usage struct {
				Output int `json:"output_tokens"`
			}
			Error struct{ Message string }
		}
		if err := json.Unmarshal([]byte(line[5:]), &event); err != nil {
			return chatResult{}, err
		}
		switch event.Type {
		case "error":
			return chatResult{}, errors.New(credential.Redact(event.Error.Message))
		case "message_start":
			m = event.Message
		case "content_block_start":
			if event.Index != len(m.Content) {
				return chatResult{}, errors.New("模型内容块顺序错误")
			}
			m.Content = append(m.Content, event.Block)
			text.Reset()
			args.Reset()
			text.WriteString(event.Block.Text)
		case "content_block_delta", "content_block_stop":
			if event.Index < 0 || event.Index != len(m.Content)-1 {
				return chatResult{}, errors.New("模型内容块索引错误")
			}
			b := &m.Content[event.Index]
			if event.Type == "content_block_stop" {
				b.Text = text.String()
				if args.Len() > 0 {
					b.Input = json.RawMessage(args.String())
				}
			} else if event.Delta.Type == "text_delta" {
				text.WriteString(event.Delta.Text)
				if emit != nil {
					emit(event.Delta.Text)
				}
			} else if event.Delta.Type == "input_json_delta" {
				args.WriteString(event.Delta.JSON)
			}
		case "message_delta":
			m.Stop = event.Delta.Stop
			m.Usage.Output = event.Usage.Output
		case "message_stop":
			return m.result()
		}
	}
	if err := scan.Err(); err != nil {
		return chatResult{}, err
	}
	return chatResult{}, io.ErrUnexpectedEOF
}
