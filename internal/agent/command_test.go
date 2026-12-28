package agent

import (
	"os"
	"path/filepath"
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
func TestCheckRepairsAndVerifies(t *testing.T) {
	e := engine(t)
	p := fixture(t)
	if err := os.WriteFile(filepath.Join(p, "Makefile"), []byte("check:\n\t@grep -q fixed answer\n"), 0600); err != nil {
		t.Fatal(err)
	}
	m := newFake(t, `{"read":{"path":"answer","startLine":1}}`, `{"write":{"path":"answer","content":"not yet"}}`, `{"reply":"first"}`, `{"apply_patch":{"path":"answer","edits":[{"find":"not yet","replace":"fixed"}]}}`, `{"reply":"second"}`, `{"reply":"verified"}`)
	if err := e.SaveModelSettings(Settings{Endpoint: m.server.URL, Model: "test"}, "", false); err != nil {
		t.Fatal(err)
	}
	id, err := e.Create(Request{Project: p, Goal: "fix"})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Cancel(id)
	decisions := 0
	for range 600 {
		v, _ := e.Task(id)
		e.liveView(&v)
		if v.Approval != nil {
			if !strings.Contains(v.Approval.Detail, `["make","check"]`) {
				t.Fatal(v.Approval)
			}
			if err = e.DecideApproval(v.Project, id, v.Approval.ID, true); err != nil {
				t.Fatal(err)
			}
			decisions++
		}
		if v.Status == "就绪" || v.Status == "失败" {
			if decisions != 2 || v.Status != "就绪" || v.Messages[1].Text != "verified" {
				t.Fatal(decisions, v)
			}
			steps := v.Messages[1].Steps
			if len(steps) != 5 || steps[2].Error == "" || !strings.HasPrefix(steps[4].Output, "exit 0") {
				t.Fatal(steps)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("verification stalled")
}
