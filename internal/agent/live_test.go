package agent

import (
	"context"
	"testing"
	"time"

	"devops-agent/internal/coding"
)

func TestApprovalBoundToTaskProjectAndRequest(t *testing.T) {
	e := engine(t)
	l := &liveTurn{project: "p"}
	e.live.Store("t", l)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	done := make(chan bool, 1)
	go func() { done <- e.ask(ctx, "t", l, coding.Approval{Kind: "test"}) }()
	v := Task{ID: "t", Request: Request{Project: "p"}}
	for v.Approval == nil && ctx.Err() == nil {
		e.liveView(&v)
		time.Sleep(time.Millisecond)
	}
	if v.Approval == nil {
		t.Fatal("missing approval")
	}
	id := v.Approval.ID
	if e.DecideApproval("other", "t", id, true) == nil || e.DecideApproval("p", "t", "old", true) == nil {
		t.Fatal("mismatched approval accepted")
	}
	if err := e.DecideApproval("p", "t", id, true); err != nil {
		t.Fatal(err)
	}
	if !<-done || e.DecideApproval("p", "t", id, true) == nil {
		t.Fatal("approval must be single use")
	}
}
