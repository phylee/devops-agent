package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	llm "devops-agent/internal/model"
	"devops-agent/internal/workspace"
)

// actionSet 判断模型给出的 JSON 对象是否包含至少一个可执行动作。
func actionSet(a agentAction) bool {
	return a.Op != "" || strings.TrimSpace(a.Reply) != "" || a.Tree != nil || a.Edit != nil || a.List != "" ||
		a.Read != "" || a.Search != "" || a.Write != nil || a.Delete != "" || a.Skill != "" || a.Tool != nil
}

// actionFromToolCall 把原生 function call 转成内部动作。参数用 JSON 字符串返回，
// 这里做一次宽松解析，兼容 arguments 为空或带未转义换行的情况。
func actionFromToolCall(call llm.ChatToolCall) (agentAction, error) {
	name := strings.TrimSpace(call.Function.Name)
	raw := strings.TrimSpace(string(call.Function.Arguments))
	if raw == "" {
		raw = "{}"
	}
	decode := func(dst any) error {
		if err := json.Unmarshal([]byte(repairJSON(raw)), dst); err != nil {
			return fmt.Errorf("%s 的参数不是合法 JSON：%w", name, err)
		}
		return nil
	}
	if name == "edit" || name == "write" {
		if err := validateMutation(name, []byte(raw)); err != nil {
			return agentAction{}, err
		}
	}
	switch name {
	case "devops", "trigger", "plan", "run_command", "git_status", "git_log", "git_diff":
		if !json.Valid([]byte(raw)) {
			return agentAction{}, errors.New("参数无效")
		}
		return agentAction{Op: name, Args: json.RawMessage(raw)}, nil
	case "read":
		var in struct {
			StartLine, EndLine int
			Path               string `json:"path"`
		}
		if err := decode(&in); err != nil {
			return agentAction{}, err
		}
		if strings.TrimSpace(in.Path) == "" {
			return agentAction{}, errors.New("read 缺少 path")
		}
		return agentAction{Read: in.Path, StartLine: in.StartLine, EndLine: in.EndLine}, nil
	case "write":
		var in struct {
			Path    string `json:"path"`
			Content string `json:"content"`
		}
		if err := decode(&in); err != nil {
			return agentAction{}, err
		}
		if strings.TrimSpace(in.Path) == "" {
			return agentAction{}, errors.New("write 缺少 path")
		}
		return agentAction{Write: &localWrite{Path: in.Path, Content: in.Content}}, nil
	case "edit":
		var in workspace.LocalEdit
		if err := decode(&in); err != nil {
			return agentAction{}, err
		}
		if strings.TrimSpace(in.Path) == "" {
			return agentAction{}, errors.New("edit 缺少 path")
		}
		if in.Line == 0 && in.Find == "" {
			return agentAction{}, errors.New("edit 需要 find 或 line")
		}
		return agentAction{Edit: &in}, nil
	case "apply_patch":
		var p struct {
			Path  string
			Edits []json.RawMessage
		}
		if decode(&p) != nil || p.Path == "" || len(p.Edits) == 0 || len(p.Edits) > 50 {
			return agentAction{}, errors.New("补丁参数无效")
		}
		a := agentAction{Edit: &workspace.LocalEdit{Path: p.Path}}
		for _, raw := range p.Edits {
			var x workspace.LocalEdit
			if validateMutation("edit", raw) != nil || json.Unmarshal(raw, &x) != nil || x.Find == "" || x.Line != 0 {
				return agentAction{}, errors.New("补丁需要 find 和 replace")
			}
			a.Patch = append(a.Patch, x)
		}
		return a, nil
	case "search":
		var in struct {
			Query string `json:"query"`
			Text  string `json:"text"`
		}
		if err := decode(&in); err != nil {
			return agentAction{}, err
		}
		q := in.Query
		if strings.TrimSpace(q) == "" {
			q = in.Text
		}
		if strings.TrimSpace(q) == "" {
			return agentAction{}, errors.New("search 缺少 query")
		}
		var query workspace.Query
		if err := decode(&query); err != nil {
			return agentAction{}, err
		}
		query.Query = q
		return agentAction{Search: q, Query: &query}, nil
	case "tree":
		var in struct {
			Path  string `json:"path"`
			Depth int    `json:"depth"`
		}
		if err := decode(&in); err != nil {
			return agentAction{}, err
		}
		if strings.TrimSpace(in.Path) == "" {
			in.Path = "."
		}
		return agentAction{Tree: &treeRequest{Path: in.Path, Depth: in.Depth}}, nil
	case "list":
		var in struct {
			Path string `json:"path"`
		}
		if err := decode(&in); err != nil {
			return agentAction{}, err
		}
		if strings.TrimSpace(in.Path) == "" {
			in.Path = "."
		}
		return agentAction{List: in.Path}, nil
	case "delete":
		var in struct {
			Path string `json:"path"`
		}
		if err := decode(&in); err != nil {
			return agentAction{}, err
		}
		if strings.TrimSpace(in.Path) == "" {
			return agentAction{}, errors.New("delete 缺少 path")
		}
		return agentAction{Delete: in.Path}, nil
	case "skill":
		var in struct {
			Name string `json:"name"`
		}
		if err := decode(&in); err != nil {
			return agentAction{}, err
		}
		if strings.TrimSpace(in.Name) == "" {
			return agentAction{}, errors.New("skill 缺少 name")
		}
		return agentAction{Skill: in.Name}, nil
	case "mcp_call", "tool":
		var in toolRequest
		if err := decode(&in); err != nil {
			return agentAction{}, err
		}
		if strings.TrimSpace(in.Server) == "" || strings.TrimSpace(in.Tool) == "" {
			return agentAction{}, errors.New("mcp_call 缺少 server 或 tool")
		}
		if in.Arguments == nil {
			in.Arguments = map[string]any{}
		}
		return agentAction{Tool: &in}, nil
	default:
		return agentAction{}, fmt.Errorf("未知工具 %q", name)
	}
}

// looksLikeDSML 识别 DeepSeek 原生的 DSML / XML 工具标记，避免把这类文本当成最终回复。
func looksLikeDSML(s string) bool {
	if strings.Contains(s, "DSML") && strings.Contains(s, "<") && strings.Contains(s, "invoke") {
		return true
	}
	lower := strings.ToLower(s)
	return strings.Contains(lower, "tool_calls>") && strings.Contains(lower, "invoke")
}

// toolsUnsupported 判断端点是否因为不支持 tools 参数而拒绝了请求。
func toolsUnsupported(err error) bool {
	var he *llm.ModelHTTPError
	if !errors.As(err, &he) {
		return false
	}
	if he.Status != 400 && he.Status != 404 && he.Status != 422 && he.Status != 501 {
		return false
	}
	body := strings.ToLower(he.Body)
	return (strings.Contains(body, "tools") || strings.Contains(body, "tool_choice") || strings.Contains(body, "function calling")) && (strings.Contains(body, "unsupported") || strings.Contains(body, "not support") ||
		strings.Contains(body, "unknown") || strings.Contains(body, "not allowed"))
}
