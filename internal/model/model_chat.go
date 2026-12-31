package model

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"devops-agent/internal/credential"
	"devops-agent/internal/textutil"
)

type ChatMessage struct {
	Reasoning  []json.RawMessage `json:"-"`
	Role       string            `json:"role"`
	Content    string            `json:"content"`
	ToolCalls  []ChatToolCall    `json:"tool_calls,omitempty"`
	ToolCallID string            `json:"tool_call_id,omitempty"`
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
	Reasoning []json.RawMessage
	Usage     Usage
	Finish    string
	Content   string
	ToolCalls []ChatToolCall
}

func (e *Service) Chat(ctx context.Context, s Settings, messages []ChatMessage) (string, error) {
	res, err := e.ChatWithTools(ctx, s, messages, nil)
	return res.Content, err
}

// ChatWithTools 使用提供商配置的协议发送消息和可选工具。
func (e *Service) ChatWithTools(ctx context.Context, s Settings, messages []ChatMessage, tools []map[string]any) (chatResult, error) {
	return e.request(ctx, s, messages, tools, nil)
}
func (e *Service) request(ctx context.Context, s Settings, messages []ChatMessage, tools []map[string]any, emit func(string)) (chatResult, error) {
	if err := validateModelEndpoint(s.Endpoint); err != nil {
		return chatResult{}, err
	}
	model, err := e.connectionModel(s.ModelID, s.Endpoint)
	token := model.APIKey
	if err != nil {
		return chatResult{}, err
	}
	if err := validateProtocol(model.Protocol); err != nil {
		return chatResult{}, err
	}
	var payload map[string]any
	var path string
	switch model.Protocol {
	case "openai-responses":
		path = "/responses"
		payload, err = responsesPayload(s.Model, messages, tools, emit != nil)
	case "anthropic":
		path = "/messages"
		payload, err = anthropicPayload(s.Model, messages, tools, emit != nil)
	default:
		path = "/chat/completions"
		payload = map[string]any{"model": s.Model, "messages": messages}
		if len(tools) > 0 {
			payload["tools"] = tools
			payload["tool_choice"] = "auto"
		}
		if emit != nil {
			payload["stream"] = true
			payload["stream_options"] = map[string]bool{"include_usage": true}
		}
	}
	if err != nil {
		return chatResult{}, err
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return chatResult{}, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", modelAPIURL(s.Endpoint, path), bytes.NewReader(b))
	if err != nil {
		return chatResult{}, err
	}
	req.Header = modelHeaders(model.Protocol, token)
	req.Header.Set("Content-Type", "application/json")
	client, err := model.Network.Client(2 * time.Minute)
	if err != nil {
		return chatResult{}, err
	}
	var res *http.Response
	for attempt := 0; ; attempt++ {
		if attempt > 0 {
			req.Body, _ = req.GetBody()
		}
		res, err = client.Do(req)
		if ctx.Err() != nil {
			if res != nil {
				res.Body.Close()
			}
			return chatResult{}, ctx.Err()
		}
		if attempt >= 2 {
			break
		}
		delay := time.Second << attempt
		if err != nil {
			var ne net.Error
			if !errors.As(err, &ne) || !ne.Timeout() {
				break
			}
		} else {
			switch res.StatusCode {
			case 429, 502, 503, 504:
			default:
				goto done
			}
			if h := res.Header.Get("Retry-After"); h != "" {
				n, x := strconv.Atoi(h)
				if x != nil || n > 30 || n < 0 {
					break
				}
				delay = time.Duration(n) * time.Second
			}
			res.Body.Close()
		}
		select {
		case <-ctx.Done():
			return chatResult{}, ctx.Err()
		case <-time.After(delay):
		}
	}
done:
	if err != nil {
		return chatResult{}, err
	}
	defer res.Body.Close()
	if res.StatusCode == 200 && strings.Contains(res.Header.Get("Content-Type"), "text/event-stream") {
		if model.Protocol == "openai-responses" {
			return responsesStream(res.Body, emit)
		}
		if model.Protocol == "anthropic" {
			return anthropicStream(res.Body, emit)
		}
		return streamResponse(res.Body, emit)
	}
	body, readErr := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if readErr != nil {
		return chatResult{}, readErr
	}
	if res.StatusCode != 200 {
		return chatResult{}, &ModelHTTPError{Status: res.StatusCode, Body: string(body)}
	}
	if model.Protocol == "anthropic" {
		return anthropicResponse(body)
	}
	if model.Protocol == "openai-responses" {
		return parseResponses(body)
	}
	var data struct {
		Usage   Usage
		Choices []struct {
			Finish  string `json:"finish_reason"`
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
	return chatResult{Usage: data.Usage, Finish: data.Choices[0].Finish, Content: msg.Content, ToolCalls: msg.ToolCalls}, nil
}

// modelHTTPError 保留响应体，便于判断端点是否支持 tools 参数。
type ModelHTTPError struct {
	Status int
	Body   string
}

func (e *ModelHTTPError) Error() string {
	hint := "模型请求失败"
	switch e.Status {
	case 401, 403:
		hint = "请检查模型认证与权限"
	case 429:
		hint = "模型请求限流"
	case 404:
		hint = "请检查模型名称和接口路径"
	case 502, 503, 504:
		hint = "模型服务暂不可用"
	}
	return hint + fmt.Sprintf("模型返回 HTTP %d：%s", e.Status, textutil.CutText(credential.Redact(strings.TrimSpace(e.Body)), 500))
}
