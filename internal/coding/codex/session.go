package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"devops-agent/internal/coding"
	"devops-agent/internal/credential"
	"devops-agent/internal/textutil"
)

const ID = "codex"

type Runtime struct{ Command string }

func (Runtime) Capabilities() coding.Capabilities {
	return coding.Capabilities{Streaming: true, Resume: true, Models: true, Approvals: true, FileChanges: true}
}

type session struct {
	*client
	thread, turn, model string
}

func (runtime Runtime) Open(ctx context.Context, o coding.Options) (coding.Session, error) {
	c, err := runtime.connect(ctx)
	if err != nil {
		return nil, err
	}
	setup, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	method := "thread/start"
	params := object{"cwd": o.Project, "approvalPolicy": "on-request", "sandbox": "workspace-write", "approvalsReviewer": "user"}
	if o.Model != "" {
		params["model"] = o.Model
	}
	if o.SessionID != "" {
		method = "thread/resume"
		params["threadId"] = o.SessionID
	}
	raw, err := c.call(setup, method, params)
	if err != nil {
		c.Close()
		return nil, err
	}
	var r struct {
		Thread         struct{ ID string }
		Cwd            string
		Sandbox        struct{ Type string }
		ApprovalPolicy string
	}
	if json.Unmarshal(raw, &r) != nil || r.Thread.ID == "" || (o.SessionID != "" && r.Thread.ID != o.SessionID) || filepath.Clean(r.Cwd) != filepath.Clean(o.Project) || (r.Sandbox.Type != "workspaceWrite" && r.Sandbox.Type != "readOnly") || r.ApprovalPolicy != "on-request" {
		c.Close()
		return nil, errors.New("Codex 会话、工作目录或沙箱策略与请求不符，已停止")
	}
	return &session{client: c, thread: r.Thread.ID, model: o.Model}, nil
}

type change struct{ Path, Diff string }
type item struct {
	Type, ID, Text, Command, Status, AggregatedOutput, Tool, Server string
	Changes                                                         []change
}
type notification struct {
	Error                                                            *struct{ Message string }
	WillRetry                                                        bool
	ThreadID, TurnID, Delta, ItemID, Command, Cwd, Reason, GrantRoot string
	Item                                                             item
	Turn                                                             struct {
		ID, Status string
		Error      *struct{ Message string }
	}
}

func (s *session) approve(ctx context.Context, p packet, n notification, t coding.Turn, patches map[string]string) error {
	var a coding.Approval
	switch p.Method {
	case "item/commandExecution/requestApproval":
		a = coding.Approval{Kind: "执行命令", Detail: strings.Join([]string{n.Cwd, n.Command, n.Reason}, "\n")}
	case "item/fileChange/requestApproval":
		a = coding.Approval{Kind: "修改文件", Detail: strings.Join([]string{n.GrantRoot, n.Reason, patches[n.ItemID]}, "\n")}
	case "item/permissions/requestApproval":
		return s.write(ctx, object{"id": p.ID, "result": object{"permissions": object{}, "scope": "turn"}})
	default:
		return s.reject(ctx, p)
	}
	decision := "decline"
	detail := strings.TrimSpace(a.Detail)
	if (n.Command != "" || patches[n.ItemID] != "") && n.ThreadID == s.thread && n.TurnID == s.turn && detail != "" && len(detail) <= 16384 && t.Approve != nil {
		a.Detail = credential.Redact(detail)
		if t.Approve(ctx, a) {
			decision = "accept"
		}
	}
	return s.write(ctx, object{"id": p.ID, "result": object{"decision": decision}})
}
func (s *session) Send(ctx context.Context, t coding.Turn) (coding.Result, error) {
	var result coding.Result
	if err := t.Emit(coding.Event{SessionID: s.thread}); err != nil {
		return result, err
	}
	params := object{"threadId": s.thread, "input": []object{{"type": "text", "text": t.Prompt, "text_elements": []any{}}}}
	if s.model != "" {
		params["model"] = s.model
	}
	raw, err := s.call(ctx, "turn/start", params)
	if err != nil {
		return result, err
	}
	var start notification
	if json.Unmarshal(raw, &start) != nil || start.Turn.ID == "" {
		return result, errors.New("Codex 未返回有效轮次")
	}
	s.turn = start.Turn.ID
	defer func() {
		if s.turn != "" {
			stop, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			_, _ = s.call(stop, "turn/interrupt", object{"threadId": s.thread, "turnId": s.turn})
		}
	}()
	return s.consume(ctx, t)
}
func (s *session) consume(ctx context.Context, t coding.Turn) (coding.Result, error) {
	var result coding.Result
	var deltas strings.Builder
	patches := map[string]string{}
	record := func(step coding.Step) error {
		if len(result.Steps) >= 500 {
			return errors.New("Codex 步骤过多，已停止")
		}
		result.Steps = append(result.Steps, step)
		return t.Emit(coding.Event{Step: &step})
	}
	for {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		var p packet
		if len(s.pending) > 0 {
			p = s.pending[0]
			s.pending = s.pending[1:]
		} else {
			var err error
			p, err = s.next(ctx)
			if err != nil {
				return result, err
			}
		}
		var n notification
		if len(p.ID) > 0 {
			_ = json.Unmarshal(p.Params, &n)
			if err := s.approve(ctx, p, n, t, patches); err != nil {
				return result, err
			}
			continue
		}
		switch p.Method {
		case "turn/completed", "item/agentMessage/delta", "item/completed", "item/started", "error":
		default:
			continue
		}
		if err := json.Unmarshal(p.Params, &n); err != nil {
			return result, err
		}
		if n.ThreadID != s.thread || (n.TurnID != "" && n.TurnID != s.turn) {
			continue
		}
		i := n.Item
		switch p.Method {
		case "error":
			if n.Error != nil {
				if !n.WillRetry {
					return result, errors.New(clean(n.Error.Message))
				}
				if err := record(coding.Step{Kind: "重试", Target: "Codex", Detail: clean(n.Error.Message)}); err != nil {
					return result, err
				}
			}
		case "item/agentMessage/delta":
			if deltas.Len()+len(n.Delta) > 2<<20 {
				return result, errors.New("Codex 回复过长")
			}
			deltas.WriteString(n.Delta)
			if err := t.Emit(coding.Event{Delta: n.Delta}); err != nil {
				return result, err
			}
		case "item/started":
			if i.Type == "fileChange" {
				var b strings.Builder
				for _, ch := range i.Changes {
					fmt.Fprintln(&b, ch.Path, ch.Diff)
				}
				patches[i.ID] = b.String()
			}
		case "item/completed":
			switch i.Type {
			case "agentMessage":
				if i.Text != "" {
					result.Text = textutil.CutText(i.Text, 2<<20)
				}
			case "commandExecution":
				if err := record(coding.Step{Kind: "命令", Target: clean(i.Command), Detail: i.Status, Output: clean(i.AggregatedOutput)}); err != nil {
					return result, err
				}
			case "fileChange":
				delete(patches, i.ID)
				for _, ch := range i.Changes {
					path := clean(ch.Path)
					if i.Status == "completed" && !slices.Contains(result.Files, path) {
						result.Files = append(result.Files, path)
					}
					if err := record(coding.Step{Kind: "文件", Target: path, Detail: i.Status, Output: clean(ch.Diff)}); err != nil {
						return result, err
					}
				}
			case "mcpToolCall", "webSearch", "dynamicToolCall":
				if err := record(coding.Step{Kind: i.Type, Target: clean(i.Server + " " + i.Tool), Detail: i.Status}); err != nil {
					return result, err
				}
			}
		case "turn/completed":
			if n.Turn.ID != s.turn {
				continue
			}
			s.turn = ""
			if n.Turn.Error != nil {
				return result, errors.New(clean(n.Turn.Error.Message))
			}
			if n.Turn.Status != "completed" {
				return result, fmt.Errorf("Codex 任务未完成: %s", n.Turn.Status)
			}
			if result.Text == "" {
				result.Text = deltas.String()
			}
			return result, nil
		}
	}
}
