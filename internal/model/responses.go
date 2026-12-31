package model

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"devops-agent/internal/credential"
)

func responsesPayload(model string, messages []ChatMessage, tools []map[string]any, stream bool) (map[string]any, error) {
	var input []any
	for _, m := range messages {
		if m.Role == "tool" {
			input = append(input, map[string]string{"type": "function_call_output", "call_id": m.ToolCallID, "output": m.Content})
			continue
		}
		for _, item := range m.Reasoning {
			input = append(input, item)
		}
		if m.Content != "" {
			input = append(input, map[string]string{"role": m.Role, "content": m.Content})
		}
		for _, c := range m.ToolCalls {
			input = append(input, map[string]string{"type": "function_call", "call_id": c.ID, "name": c.Function.Name, "arguments": string(c.Function.Arguments)})
		}
	}
	payload := map[string]any{"model": model, "input": input, "stream": stream, "store": false}
	if len(tools) > 0 {
		// 工具调用的下一轮在本地组装上下文，不依赖服务端保存会话。
		payload["include"] = []string{"reasoning.encrypted_content"}
		defs := make([]map[string]any, 0, len(tools))
		for _, t := range tools {
			f, ok := t["function"].(map[string]any)
			if !ok {
				return nil, errors.New("工具定义格式错误")
			}
			defs = append(defs, map[string]any{"type": "function", "name": f["name"], "description": f["description"], "parameters": f["parameters"], "strict": false})
		}
		payload["tools"] = defs
	}
	return payload, nil
}

func parseResponses(body []byte) (chatResult, error) {
	var resp struct {
		Status string
		Error  *struct{ Message string }
		Output []json.RawMessage
		Usage  struct {
			Input  int `json:"input_tokens"`
			Output int `json:"output_tokens"`
		}
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return chatResult{}, err
	}
	if resp.Error != nil {
		return chatResult{}, errors.New(credential.Redact(resp.Error.Message))
	}
	if resp.Status != "" && resp.Status != "completed" {
		return chatResult{}, errors.New("模型响应未完成：" + resp.Status)
	}
	r := chatResult{Finish: "stop", Usage: Usage{Input: resp.Usage.Input, Output: resp.Usage.Output}}
	var text strings.Builder
	for _, raw := range resp.Output {
		var item struct {
			Type, Name, Arguments string
			CallID                string `json:"call_id"`
			Encrypted             string `json:"encrypted_content"`
			Content               []struct{ Type, Text, Refusal string }
		}
		if err := json.Unmarshal(raw, &item); err != nil {
			return chatResult{}, err
		}
		switch item.Type {
		case "reasoning":
			if item.Encrypted != "" {
				r.Reasoning = append(r.Reasoning, raw)
			}
		case "message":
			for _, part := range item.Content {
				switch part.Type {
				case "output_text":
					text.WriteString(part.Text)
				case "refusal":
					return chatResult{}, errors.New("模型拒绝请求：" + credential.Redact(part.Refusal))
				}
			}
		case "function_call":
			if item.CallID == "" || item.Name == "" || !json.Valid([]byte(item.Arguments)) {
				return chatResult{}, errors.New("模型返回的工具调用不完整")
			}
			c := ChatToolCall{ID: item.CallID, Type: "function"}
			c.Function.Name = item.Name
			c.Function.Arguments = ToolCallArguments(item.Arguments)
			r.ToolCalls = append(r.ToolCalls, c)
			r.Finish = "tool_calls"
		}
	}
	r.Content = text.String()
	if r.Content == "" && len(r.ToolCalls) == 0 {
		return chatResult{}, errors.New("模型无响应内容")
	}
	return r, nil
}

func responsesStream(body io.Reader, emit func(string)) (chatResult, error) {
	scan := bufio.NewScanner(io.LimitReader(body, 16<<20))
	scan.Buffer(nil, 8<<20)
	for scan.Scan() {
		line := strings.TrimSpace(scan.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(line[5:])
		if data == "[DONE]" {
			break
		}
		var event struct {
			Type, Message   string
			Delta, Response json.RawMessage
		}
		if err := json.Unmarshal([]byte(data), &event); err != nil {
			return chatResult{}, err
		}
		switch event.Type {
		case "response.output_text.delta":
			var text string
			if err := json.Unmarshal(event.Delta, &text); err != nil {
				return chatResult{}, err
			}
			if emit != nil {
				emit(text)
			}
		case "response.completed":
			// 完成事件包含完整的文本、工具参数和用量，避免执行中断的工具调用。
			return parseResponses(event.Response)
		case "response.failed", "response.incomplete", "error":
			if event.Message != "" {
				return chatResult{}, errors.New(credential.Redact(event.Message))
			}
			var failure struct{ Error struct{ Message string } }
			if json.Unmarshal(event.Response, &failure) == nil && failure.Error.Message != "" {
				return chatResult{}, errors.New(credential.Redact(failure.Error.Message))
			}
			return chatResult{}, errors.New("模型响应未完成：" + event.Type)
		}
	}
	if err := scan.Err(); err != nil {
		return chatResult{}, err
	}
	return chatResult{}, io.ErrUnexpectedEOF
}
