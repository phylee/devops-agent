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
	var a agentAction
	if json.Unmarshal([]byte(content), &raw) != nil || len(raw) != 1 || json.Unmarshal([]byte(content), &a) != nil {
		return agentAction{}, errors.New("必须返回单个 JSON 动作")
	}
	for k, v := range raw {
		switch k {
		case "devops", "trigger", "plan", "git_status", "git_log", "git_diff", "run_command":
			return agentAction{Op: k, Args: v}, nil
		}
		if k != strings.ToLower(k) {
			return agentAction{}, errors.New("无效动作名")
		}
		if k == "write" || k == "edit" {
			if err := validateMutation(k, v); err != nil {
				return agentAction{}, err
			}
		}
	}
	return a, nil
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
