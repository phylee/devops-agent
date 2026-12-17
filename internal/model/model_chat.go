package model

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"devops-agent/internal/credential"
	"devops-agent/internal/httpclient"
	"devops-agent/internal/textutil"
)

type ChatMessage struct {
	Role       string         `json:"role"`
	Content    string         `json:"content"`
	ToolCalls  []ChatToolCall `json:"tool_calls,omitempty"`
	ToolCallID string         `json:"tool_call_id,omitempty"`
}

// chatToolCall 是 OpenAI/DeepSeek 兼容接口返回的原生工具调用。
type ChatToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string            `json:"name"`
		Arguments ToolCallArguments `json:"arguments"`
	} `json:"function"`
}

// toolCallArguments 兼容标准接口的 JSON 字符串和少数代理直接返回的对象。
// 内部统一保存成字符串，回传时仍然是标准要求的字符串形式。
type ToolCallArguments string

func (a *ToolCallArguments) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*a = ToolCallArguments(s)
		return nil
	}
	if string(b) == "null" {
		*a = ""
		return nil
	}
	*a = ToolCallArguments(string(b))
	return nil
}

type chatResult struct {
	Content   string
	ToolCalls []ChatToolCall
}

func (e *Service) Chat(ctx context.Context, s Settings, messages []ChatMessage) (string, error) {
	res, err := e.ChatWithTools(ctx, s, messages, nil)
	return res.Content, err
}

// chatWithTools 调用 OpenAI 兼容的 /chat/completions。tools 为空时退化为纯文本补全，
// 这样不支持函数调用的端点仍然可以用 JSON 动作协议工作。
func (e *Service) ChatWithTools(ctx context.Context, s Settings, messages []ChatMessage, tools []map[string]any) (chatResult, error) {
	if err := httpclient.ValidateEndpoint(s.Endpoint); err != nil {
		return chatResult{}, err
	}
	model, err := e.connectionModel(s.ModelID, s.Endpoint)
	token := model.APIKey
	if err != nil {
		return chatResult{}, err
	}
	payload := map[string]any{"model": s.Model, "messages": messages}
	if len(tools) > 0 {
		payload["tools"] = tools
		payload["tool_choice"] = "auto"
	}
	b, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(s.Endpoint, "/")+"/chat/completions", bytes.NewReader(b))
	if err != nil {
		return chatResult{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	client, err := model.Network.Client(2 * time.Minute)
	if err != nil {
		return chatResult{}, err
	}
	res, err := client.Do(req)
	if err != nil {
		return chatResult{}, err
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if res.StatusCode != 200 {
		return chatResult{}, &ModelHTTPError{Status: res.StatusCode, Body: string(body)}
	}
	var data struct {
		Choices []struct {
			Message struct {
				Content   string         `json:"content"`
				ToolCalls []ChatToolCall `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(body, &data); err != nil {
		return chatResult{}, err
	}
	if len(data.Choices) == 0 {
		return chatResult{}, errors.New("模型无响应内容")
	}
	msg := data.Choices[0].Message
	return chatResult{Content: msg.Content, ToolCalls: msg.ToolCalls}, nil
}

// modelHTTPError 保留响应体，便于判断端点是否支持 tools 参数。
type ModelHTTPError struct {
	Status int
	Body   string
}

func (e *ModelHTTPError) Error() string {
	return fmt.Sprintf("模型返回 HTTP %d：%s", e.Status, textutil.CutText(credential.Redact(strings.TrimSpace(e.Body)), 500))
}
