package agent

import (
	"context"
	"devops-agent/internal/coding"
	rules "devops-agent/internal/coding/builtin"
	"os"
	"path/filepath"
	"strings"
)

func (e *Engine) approve(ctx context.Context, t *Task, kind, detail string) bool {
	live, ok := e.live.Load(t.ID)
	return ok && e.ask(ctx, t.ID, live.(*liveTurn), coding.Approval{Kind: kind, Detail: detail})
}
func (e *Engine) authorize(ctx context.Context, t *Task, root *os.Root, a agentAction) string {
	if !rules.Allowed(t.Mode, "write") && (a.Tool != nil || a.Write != nil || a.Edit != nil || a.Delete != "") {
		return "只读或计划模式禁止修改和外部调用"
	}
	path := a.Delete
	if a.Write != nil {
		path = a.Write.Path
	}
	if a.Edit != nil {
		path = a.Edit.Path
	}
	if path == "" {
		return ""
	}
	path = filepath.Clean(strings.TrimSpace(path))
	if _, err := root.Lstat(path); err == nil && t.ReadVersions[path] == "" {
		return "请先 read 文件再修改"
	}
	if (a.Delete != "" || a.Write != nil && a.Write.Content == "") && !e.approve(ctx, t, "删除或清空文件", path) {
		return "未授权，停止此操作"
	}
	return ""
}
