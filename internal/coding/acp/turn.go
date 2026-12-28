package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"devops-agent/internal/coding"
	"devops-agent/internal/credential"
)

type block struct{ Type, Text string }
type tool struct {
	ToolCallID, Title, Kind, Status string
	RawInput                        json.RawMessage
	Locations                       []struct{ Path string }
	Content                         []struct {
		Type, Path, OldText, NewText string
		Content                      block
	}
}
type update struct {
	SessionID string
	Update    struct {
		SessionUpdate string
		Content       json.RawMessage
	}
}
type permission struct {
	SessionID string
	ToolCall  tool
	Options   []struct{ OptionID, Kind string }
}

func (s *session) permission(ctx context.Context, p packet, t coding.Turn, tools map[string]tool) error {
	var req permission
	outcome := obj{"outcome": "cancelled"}
	if json.Unmarshal(p.Params, &req) == nil && req.SessionID == s.id && t.Approve != nil {
		var yes, no string
		for _, opt := range req.Options {
			switch opt.Kind {
			case "allow_once":
				yes = opt.OptionID
			case "reject_once":
				no = opt.OptionID
			}
		}
		call := req.ToolCall
		prior := tools[call.ToolCallID]
		if call.Title == "" {
			call.Title = prior.Title
		}
		if len(call.RawInput) == 0 {
			call.RawInput = prior.RawInput
		}
		if len(call.Content) == 0 {
			call.Content = prior.Content
		}
		detail := strings.TrimSpace(call.Title + "\n" + string(call.RawInput))
		for _, b := range call.Content {
			if b.Type == "diff" {
				detail += "\n" + b.Path + "\n" + b.NewText
			}
		}
		choice := no
		if yes != "" && call.Title != "" && len(detail) <= 16384 && ctx.Err() == nil && t.Approve(ctx, coding.Approval{Kind: "执行工具", Detail: credential.Redact(detail)}) {
			choice = yes
		}
		if choice != "" && ctx.Err() == nil {
			outcome = obj{"outcome": "selected", "optionId": choice}
		}
	}
	return s.write(obj{"id": p.ID, "result": obj{"outcome": outcome}})
}

func (s *session) Send(ctx context.Context, t coding.Turn) (coding.Result, error) {
	var res coding.Result
	if err := t.Emit(coding.Event{SessionID: s.id, Models: s.models}); err != nil {
		return res, err
	}
	var reply strings.Builder
	tools := map[string]tool{}
	var end struct{ StopReason string }
	handle := func(p packet) error {
		if p.Method == "session/request_permission" {
			return s.permission(ctx, p, t, tools)
		}
		var u update
		if err := json.Unmarshal(p.Params, &u); err != nil {
			return err
		}
		if u.SessionID != s.id {
			return nil
		}
		switch u.Update.SessionUpdate {
		case "agent_message_chunk":
			var b block
			if err := json.Unmarshal(u.Update.Content, &b); err != nil {
				return err
			}
			if b.Type != "text" || b.Text == "" {
				return nil
			}
			if reply.Len()+len(b.Text) > 2<<20 {
				return errors.New("ACP 回复过长")
			}
			reply.WriteString(b.Text)
			return t.Emit(coding.Event{Delta: b.Text})
		case "tool_call", "tool_call_update":
			var raw struct{ Update json.RawMessage }
			if err := json.Unmarshal(p.Params, &raw); err != nil {
				return err
			}
			var id struct{ ToolCallID string }
			if err := json.Unmarshal(raw.Update, &id); err != nil {
				return err
			}
			call := tools[id.ToolCallID]
			if err := json.Unmarshal(raw.Update, &call); err != nil {
				return err
			}
			if len(tools)+len(res.Steps) >= 500 {
				return errors.New("ACP 工具步骤过多")
			}
			if call.Status != "completed" && call.Status != "failed" {
				tools[call.ToolCallID] = call
				return nil
			}
			delete(tools, call.ToolCallID)
			step := coding.Step{Kind: clean(call.Kind), Target: clean(call.Title), Input: clean(string(call.RawInput)), Detail: call.Status}
			var output strings.Builder
			file := func(path string) {
				path = clean(path)
				if path != "" && call.Status == "completed" && !slices.Contains(res.Files, path) {
					res.Files = append(res.Files, path)
				}
			}
			if call.Kind == "edit" || call.Kind == "delete" || call.Kind == "move" {
				for _, loc := range call.Locations {
					file(loc.Path)
				}
			}
			for _, c := range call.Content {
				switch c.Type {
				case "content":
					fmt.Fprintln(&output, c.Content.Text)
				case "diff":
					file(c.Path)
					fmt.Fprintf(&output, "%s\n修改前\n%s\n修改后\n%s\n", c.Path, c.OldText, c.NewText)
				}
			}
			step.Output = clean(output.String())
			if call.Status == "failed" {
				step.Error = "工具执行失败"
			}
			res.Steps = append(res.Steps, step)
			return t.Emit(coding.Event{Step: &step})
		}
		return nil
	}
	err := s.call(ctx, "session/prompt", obj{"sessionId": s.id, "prompt": []obj{{"type": "text", "text": t.Prompt}}}, &end, handle)
	if err != nil {
		_ = s.write(obj{"method": "session/cancel", "params": obj{"sessionId": s.id}})
		return res, err
	}
	if end.StopReason != "end_turn" {
		return res, fmt.Errorf("ACP 会话中断: %s", end.StopReason)
	}
	res.Text = reply.String()
	return res, nil
}
