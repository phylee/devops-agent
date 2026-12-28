package agent

import (
	"context"
	"errors"
	"fmt"

	"devops-agent/internal/coding"
	"devops-agent/internal/coding/acp"
)

type builtin struct {
	e    *Engine
	task *Task
}

func (b builtin) Capabilities() coding.Capabilities {
	return coding.Capabilities{Resume: true, Models: true, FileChanges: true, Undo: true}
}
func (b builtin) Open(context.Context, coding.Options) (coding.Session, error) { return b, nil }
func (b builtin) Close()                                                       {}
func (b builtin) Send(ctx context.Context, _ coding.Turn) (coding.Result, error) {
	text, files, steps, err := b.e.runTurn(ctx, b.task)
	return coding.Result{Text: text, Files: files, Steps: steps}, err
}

func (e *Engine) runtime(t *Task) (coding.Runtime, error) {
	id := coding.AgentID(t.AgentID)
	if id == coding.Builtin {
		return builtin{e, t}, nil
	}
	if r := e.runtimes[id]; r != nil {
		return r, nil
	}
	return nil, fmt.Errorf("未知 Coding Agent: %s", id)
}

func (e *Engine) taskSettings(agent, model string) (Settings, error) {
	if coding.AgentID(agent) != coding.Builtin {
		if e.runtimes[agent] == nil {
			return Settings{}, errors.New("不支持的 Coding Agent")
		}
		return Settings{ModelID: model, Model: model}, nil
	}
	cfg, err := e.SettingsForModel(model)
	if err == nil && cfg.Model == "" {
		err = errors.New("请先保存模型设置")
	}
	return cfg, err
}

func (e *Engine) dispatch(ctx context.Context, t *Task) (coding.Result, error) {
	r, err := e.runtime(t)
	if err != nil {
		return coding.Result{}, err
	}
	session, err := r.Open(ctx, coding.Options{Project: t.Project, SessionID: t.AgentSession, Model: t.Config.ModelID})
	if err != nil {
		return coding.Result{}, err
	}
	defer session.Close()
	live := &liveTurn{project: t.Project}
	if r.Capabilities().Streaming || r.Capabilities().Approvals {
		e.live.Store(t.ID, live)
		defer e.live.Delete(t.ID)
	}
	return session.Send(ctx, coding.Turn{Approve: func(ctx context.Context, a coding.Approval) bool { return e.ask(ctx, t.ID, live, a) }, Prompt: t.Messages[len(t.Messages)-1].Text, Emit: func(ev coding.Event) error {
		if ev.Delta != "" && live.append(ev.Delta) {
			e.changed(t.ID)
		}
		if ev.SessionID != "" {
			t.AgentSession = ev.SessionID
			t.AgentModels = ev.Models
			return e.save(t, "已连接 Agent 会话")
		}
		if ev.Step != nil {
			t.LiveSteps = append(t.LiveSteps, *ev.Step)
			return e.save(t, "执行步骤")
		}
		return nil
	}})
}

type AgentChoice struct{ ID, Name string }
type ACPList struct {
	Agents  []AgentChoice
	Problem string
}

func (e *Engine) ACPAgents() ACPList { return ACPList{e.acpAgents, e.acpProblem} }
func (e *Engine) ACPInfo(ctx context.Context, id string) acp.Info {
	r, ok := e.runtimes[id].(acp.Runtime)
	if !ok {
		return acp.Info{Problem: "未注册的 ACP Agent"}
	}
	return r.Detect(ctx)
}
