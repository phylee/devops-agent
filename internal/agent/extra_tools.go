package agent

import (
	"context"
	rules "devops-agent/internal/coding/builtin"
	"devops-agent/internal/credential"
	"devops-agent/internal/textutil"
	"devops-agent/internal/workspace"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

func (e *Engine) extra(ctx context.Context, t *Task, a agentAction) string {
	if !rules.Allowed(t.Mode, a.Op) {
		return "当前模式不允许该工具"
	}
	started := time.Now()
	s := Step{Kind: a.Op, Target: a.Op, Input: credential.Redact(string(a.Args))}
	if len(s.Input) > 8192 {
		return "参数过长"
	}
	t.LiveSteps = append(t.LiveSteps, s)
	if err := e.save(t, "开始 "+a.Op); err != nil {
		return "无法保存执行状态，已停止"
	}
	var out string
	var err error
	switch a.Op {
	case "devops", "trigger":
		out, err = e.devops(ctx, t, a)
	case "plan":
		var p struct{ Items []string }
		if json.Unmarshal(a.Args, &p) != nil || len(p.Items) == 0 || len(p.Items) > 16 {
			err = errors.New("计划需要 1–16 项")
			break
		}
		out = strings.Join(p.Items, "\n")
		s.Target = "任务计划"
	case "git_status":
		out, err = workspace.Git(ctx, t.Project, nil, "status", "--short")
	case "git_log":
		out, err = workspace.Git(ctx, t.Project, nil, "log", "-12", "--oneline")
	case "git_diff":
		var p struct {
			Path   string
			Staged bool
		}
		args := []string{"diff", "--no-ext-diff", "--no-textconv", "--no-color"}
		if json.Unmarshal(a.Args, &p) != nil || p.Path != "" && (!workspace.SafePath(p.Path) || strings.HasPrefix(p.Path, ":")) {
			err = errors.New("路径无效")
			break
		}
		if p.Staged {
			args = append(args, "--cached")
		}
		if p.Path == "" {
			args = append(args, "--stat")
		} else {
			args = append(args, "--", ":(literal)"+p.Path)
		}
		out, err = workspace.Git(ctx, t.Project, nil, args...)
	case "run_command":
		var c rules.Command
		if err = json.Unmarshal(a.Args, &c); err != nil {
			break
		}
		var preview string
		preview, err = c.Preview(t.Project)
		if err != nil {
			break
		}
		if !e.approve(ctx, t, "执行命令", preview) {
			err = errors.New("未授权执行，请勿重试")
			break
		}
		s.Target = c.Argv[0]
		out, err = c.Run(ctx, t.Project, func(text string) {
			if l, ok := e.live.Load(t.ID); ok {
				v := l.(*liveTurn)
				v.mu.Lock()
				v.output = textutil.CutText(text, 8192)
				v.mu.Unlock()
				e.changed(t.ID)
			}
		})
		if l, ok := e.live.Load(t.ID); ok {
			v := l.(*liveTurn)
			v.mu.Lock()
			v.output = ""
			v.mu.Unlock()
		}
	default:
		err = errors.New("未注册工具")
	}
	out = credential.Redact(out)
	s.Output = textutil.CutText(out, stepOutputLimit)
	s.Detail = time.Since(started).Round(time.Millisecond).String()
	if err != nil {
		s.Error = credential.Redact(err.Error())
		out = s.Error + "\n" + out
	}
	t.LiveSteps[len(t.LiveSteps)-1] = s
	e.save(t, "结束 "+a.Op)
	return textutil.CutText(out, toolResultLimit)
}
