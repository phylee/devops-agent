package agent

import (
	"context"
	"errors"
	"sync"
	"time"

	"devops-agent/internal/coding"
	"devops-agent/internal/identity"
)

type ApprovalView struct{ ID, Kind, Detail string }
type liveTurn struct {
	mu       sync.Mutex
	project  string
	text     []byte
	output   string
	last     time.Time
	pending  *ApprovalView
	response chan bool
}

func (e *Engine) liveView(t *Task) {
	v, ok := e.live.Load(t.ID)
	if !ok {
		return
	}
	l := v.(*liveTurn)
	l.mu.Lock()
	defer l.mu.Unlock()
	if t.Project == l.project {
		t.LiveText = string(l.text)
		if n := len(t.LiveSteps); n > 0 && l.output != "" && t.LiveSteps[n-1].Kind == "run_command" {
			t.LiveSteps[n-1].Output = l.output
		}
		t.Approval = l.pending
	}
}

func (e *Engine) DecideApproval(project, id, request string, allow bool) error {
	v, ok := e.live.Load(id)
	if ok {
		l := v.(*liveTurn)
		l.mu.Lock()
		defer l.mu.Unlock()
		if project == l.project && l.pending != nil && l.pending.ID == request {
			l.pending = nil
			l.response <- allow
			return nil
		}
	}
	return errors.New("审批已失效或不属于当前会话")
}

func (e *Engine) ask(ctx context.Context, id string, l *liveTurn, a coding.Approval) bool {
	ch := make(chan bool, 1)
	l.mu.Lock()
	l.pending = &ApprovalView{ID: identity.NewID(), Kind: a.Kind, Detail: a.Detail}
	l.response = ch
	l.mu.Unlock()
	e.changed(id)
	defer func() {
		l.mu.Lock()
		l.pending = nil
		l.response = nil
		l.mu.Unlock()
		e.changed(id)
	}()
	select {
	case <-ctx.Done():
		return false
	case allow := <-ch:
		return allow && ctx.Err() == nil
	}
}

func (l *liveTurn) append(delta string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.text = append(l.text, delta...)
	if time.Since(l.last) < 200*time.Millisecond {
		return false
	}
	l.last = time.Now()
	return true
}
