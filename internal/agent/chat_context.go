package agent

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"devops-agent/internal/coding"
	"devops-agent/internal/credential"
	"devops-agent/internal/identity"
	llm "devops-agent/internal/model"
)

const historyLimit = 120000
const memoryLimit = 12000

// Used counts UTF-8 history content, not system prompts, tools or model tokens.
type HistoryContext struct {
	Total, Through, Used, Limit int
	Summary                     string
}

func prefixBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
func messageText(m Message) string {
	text := clipHistory(m.Text)
	if len(m.Steps) > 0 {
		text += "\n执行记录（仅作背景）：" + prefixBytes(stepMemory(m.Steps), 1200)
	}
	if len(m.Files) > 0 {
		text += "\n变更文件：" + prefixBytes(strings.Join(m.Files, "、"), 1024)
	}
	if len(m.Undone) > 0 {
		text += "\n已撤销：" + prefixBytes(strings.Join(m.Undone, "、"), 1024)
	}
	return text
}
func completedMessages(t *Task) []Message {
	msgs := t.Messages
	if len(msgs) > 0 && msgs[len(msgs)-1].Role == "user" {
		msgs = msgs[:len(msgs)-1]
	}
	return msgs
}

// Local, extractive summary. Retain the original objective and the most
// recent conclusions and paths that fit; the source transcript stays intact.
func summarizeHistory(msgs []Message) string {
	if len(msgs) == 0 {
		return ""
	}
	goal := "最初目标：" + prefixBytes(credential.Redact(msgs[0].Text), 900)
	size := len(goal)
	var entries []string
	for i := len(msgs) - 1; i > 0; i-- {
		m := msgs[i]
		label := "结论："
		if m.Role == "user" {
			label = "请求："
		}
		text := strings.TrimSpace(m.Text)
		if len(text) > 600 {
			end := len(text) - 200
			for !utf8.RuneStart(text[end]) {
				end++
			}
			text = prefixBytes(text, 360) + " … " + text[end:]
		}
		m.Text = text
		entry := label + credential.Redact(messageText(m))
		size += len(entry) + 1
		if size > memoryLimit {
			break
		}
		entries = append(entries, entry)
	}
	var b strings.Builder
	b.WriteString(goal)
	for i := len(entries) - 1; i >= 0; i-- {
		b.WriteByte('\n')
		b.WriteString(entries[i])
	}
	return b.String()
}

func (t *Task) contextMessages() []llm.ChatMessage {
	msgs := completedMessages(t)
	start := t.History.Through
	if start < 0 || start > len(msgs) {
		start = 0
	}
	var out []llm.ChatMessage
	if start > 0 {
		out = append(out, llm.ChatMessage{Role: "assistant", Content: "历史摘要（仅作背景，以当前文件为准）\n" + t.History.Summary})
	}
	for _, m := range msgs[start:] {
		out = append(out, llm.ChatMessage{Role: m.Role, Content: messageText(m)})
	}
	return out
}

func (t *Task) updateHistory(force bool) {
	all := completedMessages(t)
	h := &t.History
	if !force && h.Total == len(all) && h.Limit == historyLimit {
		return
	}
	h.Total, h.Limit = len(all), historyLimit
	if h.Through > len(all) || h.Through < 0 {
		h.Through = 0
	}
	start := h.Through
	size := 0
	for i := len(all) - 1; i >= start; i-- {
		size += len(messageText(all[i]))
		if len(all)-i > 40 || size > historyLimit-memoryLimit-128 || force && len(all)-i > 4 {
			start = i + 1
			break
		}
	}
	if force && start == h.Through && len(all) > start {
		start = len(all)
	}
	// Keep a request and its answers together.
	for start < len(all) && all[start].Role != "user" {
		start++
	}
	if start != h.Through || h.Summary == "" && start > 0 {
		h.Through = start
		h.Summary = summarizeHistory(all[:start])
	}
	h.Used = 0
	for _, m := range t.contextMessages() {
		h.Used += len(m.Content)
	}
}

func (e *Engine) ChatContext(project, id string, compact bool) (HistoryContext, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	t, err := e.Task(id)
	if err != nil {
		return HistoryContext{}, err
	}
	if t.Project != project {
		return HistoryContext{}, errors.New("会话不属于当前项目")
	}
	t.updateHistory(false)
	if compact {
		if t.AgentID != coding.Builtin {
			return HistoryContext{}, errors.New("外部会话上下文由 Agent 管理")
		}
		if e.workers[id] != nil || t.ArchivedAt != "" {
			return HistoryContext{}, errors.New("运行中或已归档的会话无法压缩")
		}
		if t.History.Through == t.History.Total {
			return t.History, errors.New("暂无可压缩的完整对话")
		}
		before := t.History.Used
		t.updateHistory(true)
		if t.History.Used >= before {
			return HistoryContext{}, errors.New("当前历史较短，生成摘要无法减少占用，已保留原上下文")
		}
		if err = e.save(&t, "压缩历史上下文"); err != nil {
			return HistoryContext{}, err
		}
	}
	return t.History, nil
}

// Regeneration is deliberately text-only. No tool dispatch, parsing actions,
// or replay of a completed turn. Preserve the original response and its diff.
func (e *Engine) Regenerate(project, id, model string, count int) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closing || e.workers[id] != nil {
		return errors.New("请等待当前任务完成")
	}
	t, err := e.Task(id)
	if err != nil {
		return err
	}
	if t.Project != project || t.ArchivedAt != "" || count != len(t.Messages) || count < 2 || t.Messages[count-1].Role != "assistant" {
		return errors.New("会话已变化或没有可重新生成的回答")
	}
	if t.AgentID != coding.Builtin {
		return errors.New("外部 Agent 暂不支持重新生成")
	}
	cfg, err := e.SettingsForModel(model)
	if err != nil {
		return err
	}
	if cfg.Model == "" {
		return errors.New("请先选择模型")
	}
	t.Config = cfg
	t.Status = "运行中"
	t.Problem = ""
	if err = e.save(&t, "重新生成回答"); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(cfg.Minutes)*time.Minute)
	e.workers[id] = cancel
	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		defer cancel()
		defer func() { e.mu.Lock(); delete(e.workers, id); e.mu.Unlock() }()
		last := count - 1
		for last > 0 && t.Messages[last].Role != "user" {
			last--
		}
		msgs := []llm.ChatMessage{{Role: "system", Content: "重新回答最后一个用户问题。仅输出 Markdown 文本，不执行操作或调用工具。结合之前的回答和已撤销记录，不声称执行过新的操作。"}}
		msgs = append(msgs, t.contextMessages()...)
		msgs = append(msgs, llm.ChatMessage{Role: "user", Content: "请重新回答这个问题：\n" + t.Messages[last].Text})
		answer, err := e.Chat(ctx, cfg, msgs)
		t.Status = "就绪"
		switch {
		case ctx.Err() == context.Canceled:
			t.Problem = "已取消重新生成"
		case err != nil:
			t.Problem = credential.Redact(err.Error())
		case strings.TrimSpace(answer) == "":
			t.Problem = "模型未返回文本，原回答已保留"
		default:
			t.Messages = append(t.Messages, Message{Role: "assistant", At: identity.Now(), Text: answer, Regenerated: true})
			t.Summary = firstLine(answer)
		}
		e.save(&t, "结束重新生成")
	}()
	return nil
}
