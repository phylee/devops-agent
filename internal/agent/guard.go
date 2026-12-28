package agent

import (
	"devops-agent/internal/identity"
	llm "devops-agent/internal/model"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

func normalizeCalls(calls []llm.ChatToolCall, round int) {
	seen := map[string]bool{}
	for i := range calls {
		c := &calls[i]
		if c.Type == "" {
			c.Type = "function"
		}
		if strings.TrimSpace(c.ID) == "" || seen[c.ID] {
			c.ID = fmt.Sprintf("call_%d_%d", round, i)
			for seen[c.ID] {
				c.ID += "_"
			}
		}
		seen[c.ID] = true
	}
}
func validateMutation(name string, b []byte) error {
	var fields map[string]json.RawMessage
	if json.Unmarshal(b, &fields) != nil {
		return errors.New("无效的修改参数")
	}
	for k := range fields {
		if k != strings.ToLower(k) {
			return errors.New("修改参数名需使用小写")
		}
	}
	key := "content"
	if name == "edit" {
		key = "replace"
	}
	var s *string
	if json.Unmarshal(fields[key], &s) != nil || s == nil {
		return fmt.Errorf("%s 需要字符串字段 %s", name, key)
	}
	return nil
}
func strictAction(content string) (agentAction, error) {
	var raw map[string]json.RawMessage
	if json.Unmarshal([]byte(content), &raw) != nil || len(raw) != 1 {
		return agentAction{}, errors.New("必须返回单个 JSON 动作")
	}
	for k, v := range raw {
		if k == "reply" {
			var reply string
			err := json.Unmarshal(v, &reply)
			return agentAction{Reply: reply}, err
		}
		if len(v) > 0 && v[0] == '"' {
			field := "path"
			switch k {
			case "skill":
				field = "name"
			case "search":
				field = "query"
			case "read", "list", "delete":
			default:
				return agentAction{}, errors.New("无效动作参数")
			}
			v, _ = json.Marshal(map[string]json.RawMessage{field: v})
		}
		if len(v) == 0 || v[0] != '{' {
			return agentAction{}, errors.New("动作参数应为对象")
		}
		var call llm.ChatToolCall
		call.Function.Name = k
		call.Function.Arguments = llm.ToolCallArguments(v)
		return actionFromToolCall(call)
	}
	return agentAction{}, errors.New("缺少动作")
}

type callGuard struct {
	last  string
	count int
}

func (g *callGuard) check(a agentAction) string {
	data, _ := json.Marshal(a)
	key := identity.Digest(append(data, a.Args...)) + a.Op
	if key != g.last {
		g.last = key
		g.count = 0
	}
	g.count++
	if g.count >= 3 || g.count > 1 && (a.Op == "trigger" || a.Tool != nil || a.Write != nil || a.Delete != "" || a.Edit != nil) {
		return "重复操作已拦截，请使用已有结果或更换方案"
	}
	return ""
}
