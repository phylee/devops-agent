package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"devops-agent/internal/credential"
	llm "devops-agent/internal/model"
	"devops-agent/internal/textutil"
	"devops-agent/internal/workspace"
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
	if ctx.Err() != nil {
		return "任务已取消"
	}
	// Serialize only operations on the same file; model calls and other files remain concurrent.
	var path string
	mutation := false
	applied := false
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
		if !workspace.SafePath(path) {
			return "路径无效或属于敏感文件"
		}
		lockKey, lock := e.changeLock(t.Project, path)
		lock.Lock()
		defer lock.Unlock()
		if ctx.Err() != nil {
			return "任务已取消"
		}
		if mutation && t.ReadVersions[path] == "" {
			if owner, ok := e.fileOwners.Load(lockKey); ok && owner != t.ID {
				return "此文件已被其他会话修改，请先读取文件再修改"
			}
		}
		defer func() {
			if applied {
				e.fileOwners.Store(lockKey, t.ID)
			}
		}()
		if mutation && t.ReadVersions[path] != "" {
			current, err := workspace.LocalVersion(root, path)
			if err != nil || current != t.ReadVersions[path] {
				msg := "文件在读取后已变化，请重新读取再修改，避免覆盖其他会话的改动"
				t.LiveSteps = append(t.LiveSteps, Step{Kind: "conflict", Target: path, Error: msg})
				e.save(t, msg)
				return msg
			}
		}
		defer func() {
			if !applied {
				return
			}
			if version, err := workspace.LocalVersion(root, path); err == nil {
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
		t.LiveSteps = append(t.LiveSteps, Step{Kind: "tool", Target: target, Input: textutil.CutText(credential.Redact(input), stepOutputLimit)})
		e.save(t, "调用 MCP 工具 "+target)
		out, callErr := e.CallTask(ctx, t.ID, action.Tool.Server, action.Tool.Tool, action.Tool.Arguments)
		step := &t.LiveSteps[len(t.LiveSteps)-1]
		if callErr != nil {
			observations += "\n工具调用失败 (" + target + "): " + credential.Redact(callErr.Error())
			step.Error = textutil.CutText(credential.Redact(callErr.Error()), 4096)
			e.save(t, "工具调用失败 "+target)
		} else {
			observations += "\n工具结果 (" + target + "):\n" + textutil.CutText(credential.Redact(out), toolResultLimit)
			step.Output = textutil.CutText(credential.Redact(out), stepOutputLimit)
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
			observations += "\n无法加载 Skill " + action.Skill + ": " + credential.Redact(err.Error())
			break
		}
		t.Skill, t.SkillVersion = skill.Name, skill.Version
		observations += "\n## Skill: " + skill.Name + "\n" + textutil.CutText(skill.ContextText(), 65536)
		t.LiveSteps = append(t.LiveSteps, Step{Kind: "skill", Target: skill.Name})
		e.save(t, "加载 Skill "+skill.Name)
	case action.Tree != nil:
		rel := filepath.Clean(strings.TrimSpace(action.Tree.Path))
		text, err := workspace.TreeLocal(root, rel, action.Tree.Depth)
		if err != nil {
			observations += "\n查看结构 " + rel + " 失败: " + credential.Redact(err.Error())
			t.LiveSteps = append(t.LiveSteps, Step{Kind: "tree", Target: rel, Error: textutil.CutText(credential.Redact(err.Error()), 300)})
			e.save(t, "查看结构失败 "+rel)
		} else {
			observations += "\n## 项目结构 " + rel + "\n" + text
			t.LiveSteps = append(t.LiveSteps, Step{Kind: "tree", Target: rel, Output: textutil.CutText(text, stepOutputLimit)})
			e.save(t, "查看结构 "+rel)
		}
	case action.Edit != nil:
		rel := filepath.Clean(strings.TrimSpace(action.Edit.Path))
		msg, err := e.recordChange(ctx, t, root, rel, action)
		if err != nil {
			observations += "\n编辑 " + rel + " 失败: " + credential.Redact(err.Error())
			t.LiveSteps = append(t.LiveSteps, Step{Kind: "edit", Target: rel, Error: textutil.CutText(credential.Redact(err.Error()), 300)})
			e.save(t, "编辑文件失败 "+rel)
		} else {
			applied = true
			changed[rel] = true
			observations += "\n" + msg
			input, _ := json.MarshalIndent(action.Edit, "", "  ")
			if len(action.Patch) > 0 {
				input, _ = json.MarshalIndent(action.Patch, "", "  ")
			}
			t.LiveSteps = append(t.LiveSteps, Step{Kind: "edit", Target: rel, Input: textutil.CutText(credential.Redact(string(input)), stepOutputLimit), Output: msg})
			e.save(t, "编辑文件 "+rel)
		}
	case action.Write != nil:
		rel := filepath.Clean(strings.TrimSpace(action.Write.Path))
		n := len(action.Write.Content)
		_, err := e.recordChange(ctx, t, root, rel, action)
		if err != nil {
			observations += "\n写入 " + rel + " 失败: " + credential.Redact(err.Error())
			t.LiveSteps = append(t.LiveSteps, Step{Kind: "write", Target: rel, Error: textutil.CutText(credential.Redact(err.Error()), 300)})
			e.save(t, "写入文件失败 "+rel)
		} else {
			applied = true
			changed[rel] = true
			observations += fmt.Sprintf("\n已写入 %s（%d 字节）。", rel, n)
			input, _ := json.MarshalIndent(map[string]string{"path": rel, "content": action.Write.Content}, "", "  ")
			t.LiveSteps = append(t.LiveSteps, Step{Kind: "write", Target: rel, Detail: fmt.Sprintf("%d 字节", n), Input: textutil.CutText(credential.Redact(string(input)), stepOutputLimit), Output: fmt.Sprintf("已写入 %s（%d 字节）", rel, n)})
			e.save(t, "写入文件 "+rel)
		}
	case action.Search != "":
		var text string
		var err error
		if action.Query != nil {
			text, err = workspace.Search(ctx, t.Project, *action.Query)
		} else {
			text, err = workspace.SearchLocal(ctx, t.Project, action.Search)
		}
		text = credential.Redact(text)
		action.Search = credential.Redact(action.Search)
		if err != nil {
			observations += "\n搜索 " + action.Search + " 失败: " + credential.Redact(err.Error())
			t.LiveSteps = append(t.LiveSteps, Step{Kind: "search", Target: action.Search, Error: textutil.CutText(credential.Redact(err.Error()), 300)})
			e.save(t, "搜索失败 "+action.Search)
		} else {
			observations += "\n## 搜索 " + action.Search + "\n" + credential.Redact(text)
			t.LiveSteps = append(t.LiveSteps, Step{Kind: "search", Target: action.Search, Output: textutil.CutText(text, stepOutputLimit)})
			e.save(t, "搜索 "+action.Search)
		}
	case action.Read != "":
		rel := filepath.Clean(strings.TrimSpace(action.Read))
		text, version, err := workspace.ReadRange(root, rel, action.StartLine, action.EndLine)
		if err != nil {
			observations += "\n读取 " + rel + " 失败: " + credential.Redact(err.Error())
			t.LiveSteps = append(t.LiveSteps, Step{Kind: "read", Target: rel, Error: textutil.CutText(credential.Redact(err.Error()), 300)})
			e.save(t, "读取文件失败 "+rel)
		} else {
			if t.ReadVersions == nil {
				t.ReadVersions = map[string]string{}
			}
			t.ReadVersions[rel] = version
			observations += "\n## 文件 " + rel + "\n" + text
			t.LiveSteps = append(t.LiveSteps, Step{Kind: "read", Target: rel, Detail: fmt.Sprintf("%d 行", strings.Count(text, "\n")+1), Output: textutil.CutText(text, stepOutputLimit)})
			e.save(t, "读取文件 "+rel)
		}
	case action.List != "":
		rel := filepath.Clean(strings.TrimSpace(action.List))
		items, err := workspace.ListLocal(root, rel)
		if err != nil {
			observations += "\n列出 " + rel + " 失败: " + credential.Redact(err.Error())
			t.LiveSteps = append(t.LiveSteps, Step{Kind: "list", Target: rel, Error: textutil.CutText(credential.Redact(err.Error()), 300)})
			e.save(t, "列出目录失败 "+rel)
		} else {
			observations += "\n## 目录 " + rel + "\n" + strings.Join(items, "\n")
			t.LiveSteps = append(t.LiveSteps, Step{Kind: "list", Target: rel, Detail: fmt.Sprintf("%d 项", len(items)), Output: textutil.CutText(strings.Join(items, "\n"), stepOutputLimit)})
			e.save(t, "列出目录 "+rel)
		}
	case action.Delete != "":
		rel := filepath.Clean(strings.TrimSpace(action.Delete))
		if _, err := e.recordChange(ctx, t, root, rel, action); err != nil {
			observations += "\n删除 " + rel + " 失败: " + credential.Redact(err.Error())
			t.LiveSteps = append(t.LiveSteps, Step{Kind: "delete", Target: rel, Error: textutil.CutText(credential.Redact(err.Error()), 300)})
			e.save(t, "删除文件失败 "+rel)
		} else {
			applied = true
			changed[rel] = true
			observations += "\n已删除 " + rel + "。"
			t.LiveSteps = append(t.LiveSteps, Step{Kind: "delete", Target: rel})
			e.save(t, "删除文件 "+rel)
		}
	}
	return observations
}

// compactMessages 把较早的工具结果压缩成短摘要，防止原生工具调用协议把
// 整个会话撑爆模型上下文。保留 tool_call_id，配对关系不变；最近的几条结果
// 优先保留完整内容。
func compactMessages(messages []llm.ChatMessage, limit int) {
	total := 0
	for _, m := range messages {
		total += len(m.Content)
		if len(m.ToolCalls) > 0 {
			b, _ := json.Marshal(m.ToolCalls)
			total += len(b)
		}
	}
	if total <= limit {
		return
	}
	toolIndexes := make([]int, 0, 8)
	for i := range messages {
		if messages[i].Role == "tool" || (messages[i].Role == "user" && strings.HasPrefix(messages[i].Content, "## 工具结果")) {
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
		messages[idx].Content = prefixBytes(messages[idx].Content, 400) + "\n…(较早的工具输出已省略)"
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
		messages[idx].Content = prefixBytes(messages[idx].Content, 200) + "\n…(较早的工具输出已省略)"
	}
}
