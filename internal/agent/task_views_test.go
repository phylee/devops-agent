package agent

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestTaskSummariesAndLazySteps(t *testing.T) {
	e := engine(t)
	for i := 0; i < 65; i++ {
		task := Task{ID: fmt.Sprintf("%03d", i), Request: Request{Project: "project-a"}, Status: "就绪", Updated: "2026-12-01T00:00:00Z", Messages: []Message{{Role: "user", Text: "question"}, {Role: "assistant", Text: "answer", Steps: []Step{{Output: strings.Repeat("large output", 1000)}}}}}
		if err := put(e.db, "task", task.ID, task); err != nil {
			t.Fatal(err)
		}
	}
	if err := put(e.db, "task", "other", Task{ID: "other", Request: Request{Project: "project-b"}, Messages: []Message{{Text: "other project"}}}); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for page := 0; page < 3; page++ {
		got, err := e.TaskSummaries("project-a", false, page*30)
		if err != nil {
			t.Fatal(err)
		}
		if got.HasMore != (page < 2) {
			t.Fatalf("wrong pagination: %+v", got)
		}
		for _, item := range got.Items {
			if seen[item.ID] || item.Project != "project-a" || item.MessageCount != 2 {
				t.Fatalf("bad item: %+v", item)
			}
			seen[item.ID] = true
		}
	}
	if len(seen) != 65 {
		t.Fatalf("got %d tasks", len(seen))
	}
	view, err := e.TaskView("project-a", "001")
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Messages[1].Steps) != 0 || view.Messages[1].StepsCount != 1 {
		t.Fatal("view included history steps")
	}
	steps, err := e.MessageSteps("project-a", "001", 1)
	if err != nil || len(steps) != 1 || steps[0].Output == "" {
		t.Fatalf("%+v %v", steps, err)
	}
	if _, err = e.TaskView("project-b", "001"); err == nil {
		t.Fatal("cross-project view")
	}
	if _, err = e.MessageSteps("project-b", "001", 1); err == nil {
		t.Fatal("cross-project steps")
	}
}

func TestTaskArchiveDeleteAndRetention(t *testing.T) {
	e := engine(t)
	task := Task{ID: "archived", Request: Request{Project: "p"}, Status: "就绪", Messages: []Message{{Role: "assistant", Text: "done"}}}
	if err := e.save(&task, "initial event"); err != nil {
		t.Fatal(err)
	}
	if err := e.ArchiveTask("other", task.ID, true); err == nil {
		t.Fatal("cross-project archive")
	}
	e.workers[task.ID] = func() {}
	if err := e.DeleteTask("p", task.ID); err == nil {
		t.Fatal("deleted running task")
	}
	delete(e.workers, task.ID)
	if err := e.ArchiveTask("p", task.ID, true); err != nil {
		t.Fatal(err)
	}
	got, err := e.TaskSummaries("p", true, 0)
	if err != nil || len(got.Items) != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	if err := e.Send(task.ID, "continue"); err == nil {
		t.Fatal("sent to archived task")
	}
	if err := e.ArchiveTask("p", task.ID, false); err != nil {
		t.Fatal(err)
	}
	task, _ = e.Task(task.ID)
	if task.ArchivedAt != "" {
		t.Fatal("restore failed")
	}
	at := time.Now()
	old := at.AddDate(0, 0, -31).UTC().Format(time.RFC3339Nano)
	for _, id := range []string{"expired", "unarchived", "recent", "interrupted"} {
		item := task
		item.ID = id
		item.ArchivedAt = old
		if id == "unarchived" {
			item.ArchivedAt = ""
		}
		if id == "recent" {
			item.ArchivedAt = now()
		}
		if id == "interrupted" {
			item.Status = "待恢复"
		}
		if err := e.save(&item, "event"); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.pruneArchivedTasks(at); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Task("expired"); err == nil {
		t.Fatal("expired task retained")
	}
	events, _ := e.Events("expired", 0)
	if len(events) != 0 {
		t.Fatal("orphan events")
	}
	for _, id := range []string{"unarchived", "recent", "interrupted"} {
		if _, err := e.Task(id); err != nil {
			t.Fatal(id, err)
		}
	}
	if err := e.DeleteTask("p", task.ID); err != nil {
		t.Fatal(err)
	}
	events, _ = e.Events(task.ID, 0)
	if len(events) != 0 {
		t.Fatal("delete left events")
	}
}

func TestIncidentEvidenceBoundToTask(t *testing.T) {
	e := engine(t)
	project := fixture(t)
	inspected, err := Inspect(project)
	if err != nil {
		t.Fatal(err)
	}
	project = inspected.Path
	model := newFake(t, `{"reply":"done"}`)
	if err := e.SaveModelSettings(Settings{Endpoint: model.server.URL, Model: "fixture"}, "", false); err != nil {
		t.Fatal(err)
	}
	incident := Incident{ID: "evidence", Project: project, Environment: "prod", Evidence: []Evidence{{ID: "log-1", Status: "success", Query: "error_query", Preview: "connection refused", Baseline: "2", Value: "10", From: "window-start", To: "window-end"}}}
	if err := put(e.db, "incident", incident.ID, incident); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Create(Request{Project: t.TempDir(), Goal: "fix", IncidentID: incident.ID}); err == nil {
		t.Fatal("cross-project incident accepted")
	}
	id, err := e.Create(Request{Project: project, Goal: "fix", IncidentID: incident.ID})
	if err != nil {
		t.Fatal(err)
	}
	e.wg.Wait()
	requests := strings.Join(model.requests(), "\n")
	for _, want := range []string{"connection refused", "error_query", "window-start", "Baseline"} {
		if !strings.Contains(requests, want) {
			t.Fatal("missing evidence", want)
		}
	}
	task, err := e.Task(id)
	if err != nil || task.IncidentID != incident.ID {
		t.Fatal(err)
	}
	// The pinned snapshot survives changes to the source record.
	incident.Evidence = nil
	if err := put(e.db, "incident", incident.ID, incident); err != nil {
		t.Fatal(err)
	}
	if err := e.Send(id, "continue"); err != nil {
		t.Fatal(err)
	}
	e.wg.Wait()
	requests = model.requests()[len(model.requests())-1]
	if !strings.Contains(requests, "connection refused") {
		t.Fatal("lost evidence on followup")
	}
}
