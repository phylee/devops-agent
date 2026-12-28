package agent

import (
	"strings"
	"testing"
	"time"
)

func TestCommandApproval(t *testing.T) {
	e := engine(t)
	p := fixture(t)
	model := newFake(t, `{"run_command":{"argv":["/bin/echo","verified"]}}`, `{"reply":"done"}`)
	if err := e.SaveModelSettings(Settings{Endpoint: model.server.URL, Model: "test"}, "", false); err != nil {
		t.Fatal(err)
	}
	id, err := e.Create(Request{Project: p, Goal: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Cancel(id)
	for range 300 {
		task, _ := e.Task(id)
		e.liveView(&task)
		if task.Approval != nil {
			if !strings.Contains(task.Approval.Detail, "verified") {
				t.Fatal(task.Approval)
			}
			if err = e.DecideApproval(task.Project, id, task.Approval.ID, true); err != nil {
				t.Fatal(err)
			}
			e.wg.Wait()
			task, _ = e.Task(id)
			if task.Status != "就绪" || !strings.Contains(task.Messages[1].Steps[0].Output, "exit 0") {
				t.Fatal(task)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("no approval")
}
