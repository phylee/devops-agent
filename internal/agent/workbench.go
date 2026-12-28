package agent

import (
	"context"
	"devops-agent/internal/credential"
	"devops-agent/internal/textutil"
	"devops-agent/internal/workspace"
	"errors"
	"os"
	"strings"
	"time"
)

func (e *Engine) Handoff(project, id string) (string, error) {
	t, err := e.Task(id)
	if err != nil || t.Project != project {
		return "", errors.New("未找到项目会话")
	}
	data := summarizeHistory(t.Messages)
	if len(t.LiveSteps) > 0 {
		data += "\n未完成步骤：\n" + stepMemory(t.LiveSteps)
	}
	return "请接续以下工作。摘要仅作背景，先核对当前文件和未完成事项，不重复执行已有操作。\n" + credential.Redact(data), nil
}
func (e *Engine) WorkspaceChanges(project string) ([]string, error) {
	p, err := workspace.Inspect(project)
	if err != nil {
		return nil, err
	}
	if !p.Git || p.Path != project {
		return nil, errors.New("请打开 Git 项目")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	raw, err := workspace.Git(ctx, project, nil, "status", "--porcelain=v1", "--no-renames", "--untracked-files=all", "-z")
	if err != nil {
		return nil, err
	}
	paths := []string{}
	for _, s := range strings.Split(raw, "\x00") {
		if len(s) > 3 && workspace.SafePath(s[3:]) {
			paths = append(paths, s[3:])
		}
	}
	return paths, nil
}
func (e *Engine) WorkspacePatch(project, path string) (string, error) {
	if !workspace.SafePath(path) {
		return "", errors.New("无效文件")
	}
	p, err := workspace.Inspect(project)
	if err != nil || !p.Git || p.Path != project {
		return "", errors.New("无效项目")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	args := []string{"diff", "--no-renames", "--no-ext-diff", "--no-textconv", "--no-color"}
	if p.Head != "" {
		args = append(args, p.Head)
	}
	out, err := workspace.Git(ctx, project, nil, append(args, "--", ":(literal)"+path)...)
	if err != nil {
		return "", err
	}
	if out == "" {
		root, err := os.OpenRoot(project)
		if err != nil {
			return "", err
		}
		defer root.Close()
		text, _, err := workspace.ReadLocalSnapshot(root, path)
		if err != nil {
			return "", err
		}
		out = "无 HEAD 差异，当前文件内容\n" + text
	}
	return textutil.CutText(credential.Redact(out), 96000), nil
}
