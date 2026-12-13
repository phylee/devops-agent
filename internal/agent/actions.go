package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func changedFiles(changed map[string]bool) []string {
	files := make([]string, 0, len(changed))
	for name := range changed {
		files = append(files, name)
	}
	sort.Strings(files)
	return files
}

// applyAction 执行一个动作，把结果整理成一段观察文本返回给模型。
// 它同时负责记录界面上的执行步骤。
func (e *Engine) applyAction(ctx context.Context, t *Task, root *os.Root, action agentAction, changed map[string]bool) string {
	// Serialize only operations on the same file; model calls and other files remain concurrent.
	var path string
	mutation := false
	switch {
	case action.Tool != nil || action.Skill != "" || action.Tree != nil:
	case action.Edit != nil:
		path, mutation = action.Edit.Path, true
	case action.Write != nil:
		path, mutation = action.Write.Path, true
	case action.Search != "":
	case action.Read != "":
		path = action.Read
	case action.List == "" && action.Delete != "":
		path, mutation = action.Delete, true
	}
	if mutation && strings.TrimSpace(path) == "" {
		return "路径无效"
	}
	if path != "" {
		path = filepath.Clean(strings.TrimSpace(path))
		if !safePath(path) {
			return "路径无效或属于敏感文件"
		}
		lockKey, lock := e.changeLock(t.Project, path)
		lock.Lock()
		defer lock.Unlock()
		if mutation && t.ReadVersions[path] == "" {
			if owner, ok := e.fileOwners.Load(lockKey); ok && owner != t.ID {
				return "此文件已被其他会话修改，请先读取文件再修改"
			}
		}
		defer func() {
			if mutation && changed[path] {
				e.fileOwners.Store(lockKey, t.ID)
			}
		}()
		if mutation && t.ReadVersions[path] != "" {
			current, err := localVersion(root, path)
			if err != nil || current != t.ReadVersions[path] {
				msg := "文件在读取后已变化，请重新读取再修改，避免覆盖其他会话的改动"
				t.LiveSteps = append(t.LiveSteps, Step{Kind: "conflict", Target: path, Error: msg})
				e.save(t, msg)
				return msg
			}
		}
		defer func() {
			if !mutation {
				return
			}
			if version, err := localVersion(root, path); err == nil {
				if t.ReadVersions == nil {
					t.ReadVersions = map[string]string{}
				}
				t.ReadVersions[path] = version
			} else if os.IsNotExist(err) {
				delete(t.ReadVersions, path)
			}
		}()
	}
	observations := ""
	switch {
	case action.Tool != nil:
		target := action.Tool.Server + "/" + action.Tool.Tool
		args, _ := json.MarshalIndent(action.Tool.Arguments, "", "  ")
		input := string(args)
		if input == "null" {
			input = "{}"
		}
		// 先落一条“调用中”步骤，长耗时的 MCP 调用在界面上也能立即看到。
		t.LiveSteps = append(t.LiveSteps, Step{Kind: "tool", Target: target, Input: cutText(redact(input), stepOutputLimit)})
		e.save(t, "调用 MCP 工具 "+target)
		out, callErr := e.CallTask(ctx, t.ID, action.Tool.Server, action.Tool.Tool, action.Tool.Arguments)
		step := &t.LiveSteps[len(t.LiveSteps)-1]
		if callErr != nil {
			observations += "\n工具调用失败 (" + target + "): " + redact(callErr.Error())
			step.Error = cutText(redact(callErr.Error()), 4096)
			e.save(t, "工具调用失败 "+target)
		} else {
			observations += "\n工具结果 (" + target + "):\n" + cutText(redact(out), toolResultLimit)
			step.Output = cutText(redact(out), stepOutputLimit)
			e.save(t, "完成 MCP 工具调用 "+target)
		}
	case action.Skill != "":
		if action.Skill == t.Skill {
			observations += "\nSkill " + action.Skill + " 已加载。"
			t.LiveSteps = append(t.LiveSteps, Step{Kind: "skill", Target: action.Skill, Detail: "已加载"})
			break
		}
		binding, found := Binding{}, false
		for _, b := range t.Skills {
			if b.Name == action.Skill {
				binding, found = b, true
				break
			}
		}
		if !found {
			observations += "\n该 Skill 未关联到本项目: " + action.Skill
			break
		}
		skill, err := e.skillByVersion(binding.Name, binding.Version)
		if err != nil {
			observations += "\n无法加载 Skill " + action.Skill + ": " + redact(err.Error())
			break
		}
		t.Skill, t.SkillVersion = skill.Name, skill.Version
		observations += "\n## Skill: " + skill.Name + "\n" + cutText(skill.contextText(), 65536)
		t.LiveSteps = append(t.LiveSteps, Step{Kind: "skill", Target: skill.Name})
		e.save(t, "加载 Skill "+skill.Name)
	case action.Tree != nil:
		rel := filepath.Clean(strings.TrimSpace(action.Tree.Path))
		text, err := treeLocal(root, rel, action.Tree.Depth)
		if err != nil {
			observations += "\n查看结构 " + rel + " 失败: " + redact(err.Error())
			t.LiveSteps = append(t.LiveSteps, Step{Kind: "tree", Target: rel, Error: cutText(redact(err.Error()), 300)})
			e.save(t, "查看结构失败 "+rel)
		} else {
			observations += "\n## 项目结构 " + rel + "\n" + text
			t.LiveSteps = append(t.LiveSteps, Step{Kind: "tree", Target: rel, Output: cutText(text, stepOutputLimit)})
			e.save(t, "查看结构 "+rel)
		}
	case action.Edit != nil:
		rel := filepath.Clean(strings.TrimSpace(action.Edit.Path))
		msg, err := e.recordChange(t, root, rel, action)
		if err != nil {
			observations += "\n编辑 " + rel + " 失败: " + redact(err.Error())
			t.LiveSteps = append(t.LiveSteps, Step{Kind: "edit", Target: rel, Error: cutText(redact(err.Error()), 300)})
			e.save(t, "编辑文件失败 "+rel)
		} else {
			changed[rel] = true
			observations += "\n" + msg
			input, _ := json.MarshalIndent(action.Edit, "", "  ")
			t.LiveSteps = append(t.LiveSteps, Step{Kind: "edit", Target: rel, Input: cutText(redact(string(input)), stepOutputLimit), Output: msg})
			e.save(t, "编辑文件 "+rel)
		}
	case action.Write != nil:
		rel := filepath.Clean(strings.TrimSpace(action.Write.Path))
		n := len(action.Write.Content)
		_, err := e.recordChange(t, root, rel, action)
		if err != nil {
			observations += "\n写入 " + rel + " 失败: " + redact(err.Error())
			t.LiveSteps = append(t.LiveSteps, Step{Kind: "write", Target: rel, Error: cutText(redact(err.Error()), 300)})
			e.save(t, "写入文件失败 "+rel)
		} else {
			changed[rel] = true
			observations += fmt.Sprintf("\n已写入 %s（%d 字节）。", rel, n)
			input, _ := json.MarshalIndent(map[string]string{"path": rel, "content": action.Write.Content}, "", "  ")
			t.LiveSteps = append(t.LiveSteps, Step{Kind: "write", Target: rel, Detail: fmt.Sprintf("%d 字节", n), Input: cutText(redact(string(input)), stepOutputLimit), Output: fmt.Sprintf("已写入 %s（%d 字节）", rel, n)})
			e.save(t, "写入文件 "+rel)
		}
	case action.Search != "":
		text, err := searchLocal(ctx, t, action.Search)
		if err != nil {
			observations += "\n搜索 " + action.Search + " 失败: " + redact(err.Error())
			t.LiveSteps = append(t.LiveSteps, Step{Kind: "search", Target: action.Search, Error: cutText(redact(err.Error()), 300)})
			e.save(t, "搜索失败 "+action.Search)
		} else {
			observations += "\n## 搜索 " + action.Search + "\n" + redact(text)
			t.LiveSteps = append(t.LiveSteps, Step{Kind: "search", Target: action.Search, Output: cutText(text, stepOutputLimit)})
			e.save(t, "搜索 "+action.Search)
		}
	case action.Read != "":
		rel := filepath.Clean(strings.TrimSpace(action.Read))
		text, version, err := readLocalSnapshot(root, rel)
		if err != nil {
			observations += "\n读取 " + rel + " 失败: " + redact(err.Error())
			t.LiveSteps = append(t.LiveSteps, Step{Kind: "read", Target: rel, Error: cutText(redact(err.Error()), 300)})
			e.save(t, "读取文件失败 "+rel)
		} else {
			if t.ReadVersions == nil {
				t.ReadVersions = map[string]string{}
			}
			t.ReadVersions[rel] = version
			observations += "\n## 文件 " + rel + "\n" + text
			t.LiveSteps = append(t.LiveSteps, Step{Kind: "read", Target: rel, Detail: fmt.Sprintf("%d 行", strings.Count(text, "\n")+1), Output: cutText(text, stepOutputLimit)})
			e.save(t, "读取文件 "+rel)
		}
	case action.List != "":
		rel := filepath.Clean(strings.TrimSpace(action.List))
		items, err := listLocal(root, rel)
		if err != nil {
			observations += "\n列出 " + rel + " 失败: " + redact(err.Error())
			t.LiveSteps = append(t.LiveSteps, Step{Kind: "list", Target: rel, Error: cutText(redact(err.Error()), 300)})
			e.save(t, "列出目录失败 "+rel)
		} else {
			observations += "\n## 目录 " + rel + "\n" + strings.Join(items, "\n")
			t.LiveSteps = append(t.LiveSteps, Step{Kind: "list", Target: rel, Detail: fmt.Sprintf("%d 项", len(items)), Output: cutText(strings.Join(items, "\n"), stepOutputLimit)})
			e.save(t, "列出目录 "+rel)
		}
	case action.Delete != "":
		rel := filepath.Clean(strings.TrimSpace(action.Delete))
		if _, err := e.recordChange(t, root, rel, action); err != nil {
			observations += "\n删除 " + rel + " 失败: " + redact(err.Error())
			t.LiveSteps = append(t.LiveSteps, Step{Kind: "delete", Target: rel, Error: cutText(redact(err.Error()), 300)})
			e.save(t, "删除文件失败 "+rel)
		} else {
			changed[rel] = true
			observations += "\n已删除 " + rel + "。"
			t.LiveSteps = append(t.LiveSteps, Step{Kind: "delete", Target: rel})
			e.save(t, "删除文件 "+rel)
		}
	}
	return observations
}

// actionSet 判断模型给出的 JSON 对象是否包含至少一个可执行动作。
func actionSet(a agentAction) bool {
	return strings.TrimSpace(a.Reply) != "" || a.Tree != nil || a.Edit != nil || a.List != "" ||
		a.Read != "" || a.Search != "" || a.Write != nil || a.Delete != "" || a.Skill != "" || a.Tool != nil
}

// actionFromToolCall 把原生 function call 转成内部动作。参数用 JSON 字符串返回，
// 这里做一次宽松解析，兼容 arguments 为空或带未转义换行的情况。
func actionFromToolCall(call chatToolCall) (agentAction, error) {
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
	switch name {
	case "read":
		var in struct {
			Path string `json:"path"`
		}
		if err := decode(&in); err != nil {
			return agentAction{}, err
		}
		if strings.TrimSpace(in.Path) == "" {
			return agentAction{}, errors.New("read 缺少 path")
		}
		return agentAction{Read: in.Path}, nil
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
		var in localEdit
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
		return agentAction{Search: q}, nil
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
	if strings.Contains(s, "DSML") {
		return true
	}
	lower := strings.ToLower(s)
	return strings.Contains(lower, "tool_calls>") && strings.Contains(lower, "invoke")
}

// toolsUnsupported 判断端点是否因为不支持 tools 参数而拒绝了请求。
func toolsUnsupported(err error) bool {
	var he *modelHTTPError
	if !errors.As(err, &he) {
		return false
	}
	if he.Status != 400 && he.Status != 404 && he.Status != 422 && he.Status != 501 {
		return false
	}
	body := strings.ToLower(he.Body)
	return strings.Contains(body, "tool") || strings.Contains(body, "function") ||
		strings.Contains(body, "unsupported") || strings.Contains(body, "not support") ||
		strings.Contains(body, "unknown")
}

// agentTools 是暴露给模型的原生函数定义。名称与 JSON 动作里的键保持一致，
// 这样两种协议可以共用同一套执行逻辑。
func agentTools() []map[string]any {
	fn := func(name, description string, properties map[string]any, required ...string) map[string]any {
		if required == nil {
			required = []string{}
		}
		return map[string]any{
			"type": "function",
			"function": map[string]any{
				"name":        name,
				"description": description,
				"parameters": map[string]any{
					"type":       "object",
					"properties": properties,
					"required":   required,
				},
			},
		}
	}
	path := map[string]any{"type": "string", "description": "Path relative to the repository root."}
	return []map[string]any{
		fn("tree", "Show the repository structure recursively (max depth 5).", map[string]any{
			"path":  path,
			"depth": map[string]any{"type": "integer", "description": "Depth from 1 to 5; defaults to 2."},
		}),
		fn("list", "List one directory.", map[string]any{"path": path}),
		fn("read", "Read a text file (max 128 KB).", map[string]any{"path": path}, "path"),
		fn("search", "Find a literal string in tracked and untracked text files.", map[string]any{
			"query": map[string]any{"type": "string", "description": "Literal text to search for."},
		}, "query"),
		fn("edit", "Replace one unique occurrence, or one line, in a file. Read the file first.", map[string]any{
			"path":    path,
			"find":    map[string]any{"type": "string", "description": "Exact text to replace; must occur exactly once."},
			"replace": map[string]any{"type": "string", "description": "Replacement text."},
			"line":    map[string]any{"type": "integer", "description": "1-based line number; -1 means the last non-empty line. Use with replace and without find."},
		}, "path", "replace"),
		fn("write", "Write or create a file (max 512 KB); parent directories are created.", map[string]any{
			"path":    path,
			"content": map[string]any{"type": "string", "description": "Full file content."},
		}, "path", "content"),
		fn("delete", "Delete a file.", map[string]any{"path": path}, "path"),
		fn("skill", "Load one project Skill by name.", map[string]any{
			"name": map[string]any{"type": "string", "description": "Skill name."},
		}, "name"),
		fn("mcp_call", "Call one authorized MCP tool by server id and tool name.", map[string]any{
			"server":    map[string]any{"type": "string", "description": "MCP server id."},
			"tool":      map[string]any{"type": "string", "description": "Tool name."},
			"arguments": map[string]any{"type": "object", "description": "Tool arguments as a JSON object.", "additionalProperties": true},
		}, "server", "tool"),
	}
}

// compactMessages 把较早的工具结果压缩成短摘要，防止原生工具调用协议把
// 整个会话撑爆模型上下文。保留 tool_call_id，配对关系不变；最近的几条结果
// 优先保留完整内容。
func compactMessages(messages []chatMessage, limit int) {
	total := 0
	for _, m := range messages {
		total += len(m.Content)
	}
	if total <= limit {
		return
	}
	toolIndexes := make([]int, 0, 8)
	for i := range messages {
		if messages[i].Role == "tool" {
			toolIndexes = append(toolIndexes, i)
		}
	}
	// 第一轮：压缩最近 6 条之外的工具结果。
	for n, idx := range toolIndexes {
		if total <= limit {
			return
		}
		if n >= len(toolIndexes)-6 || len(messages[idx].Content) <= 400 {
			continue
		}
		total -= len(messages[idx].Content) - 400
		messages[idx].Content = messages[idx].Content[:400] + "\n…(较早的工具输出已省略)"
	}
	// 第二轮：仍然超限时，只保留最新一条工具结果的完整内容。
	for n, idx := range toolIndexes {
		if total <= limit {
			return
		}
		if n >= len(toolIndexes)-1 || len(messages[idx].Content) <= 200 {
			continue
		}
		total -= len(messages[idx].Content) - 200
		messages[idx].Content = messages[idx].Content[:200] + "\n…(较早的工具输出已省略)"
	}
}
