package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"devops-agent/internal/workspace"
)

func TestTurnUndoAndConflict(t *testing.T) {
	e := engine(t)
	project := fixture(t)
	root, err := os.OpenRoot(project)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	task := Task{Request: Request{Project: project}, ID: "undo", Messages: []Message{{Role: "user", Text: "update"}}}
	changed := map[string]bool{}
	act := func(a agentAction) {
		t.Helper()
		msg := e.applyAction(context.Background(), &task, root, a, changed)
		if !strings.Contains(msg, "已") {
			t.Fatal(msg)
		}
	}
	read := func(name string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(project, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	create := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(project, path), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	create("z.txt", "password=xyz123\n")
	e.applyAction(t.Context(), &task, root, agentAction{Read: "answer"}, changed)
	e.applyAction(t.Context(), &task, root, agentAction{Read: "z.txt"}, changed)
	act(agentAction{Write: &localWrite{Path: "answer", Content: "first\n"}})
	act(agentAction{Edit: &workspace.LocalEdit{Path: "answer", Find: "first", Replace: "second"}})
	act(agentAction{Write: &localWrite{Path: "new.txt", Content: "hello"}})
	act(agentAction{Delete: "z.txt"})
	view, err := e.TaskView(project, task.ID)
	if err != nil || len(view.PendingFiles) != 3 {
		t.Fatal(view, err)
	}
	task.Messages = append(task.Messages, Message{Role: "assistant", Text: "done", Files: changedFiles(changed)})
	if err = e.save(&task, "done"); err != nil {
		t.Fatal(err)
	}
	diff, err := e.FileDiff(project, task.ID, 1, "answer")
	if err != nil || !strings.Contains(diff.Patch, "-local draft\n+second\n") || strings.Contains(diff.Patch, "first") {
		t.Fatal(diff, err)
	}
	diff, err = e.FileDiff(project, task.ID, 1, "z.txt")
	if err != nil || !strings.Contains(diff.Patch, "[REDACTED]") || strings.Contains(diff.Patch, "xyz123") {
		t.Fatal(diff, err)
	}
	var body []byte
	if err = e.db.QueryRow("SELECT body FROM file_changes WHERE task=? AND path='z.txt'", task.ID).Scan(&body); err != nil || bytes.Contains(body, []byte("xyz123")) {
		t.Fatal("snapshot storage", err)
	}
	if err = e.UndoFiles("other", task.ID, 1, ""); err == nil {
		t.Fatal("cross-project undo")
	}
	create("z.txt", "external")
	if err = e.UndoFiles(project, task.ID, 1, ""); err == nil || read("answer") != "second\n" || read("z.txt") != "external" || read("new.txt") != "hello" {
		t.Fatal("batch preflight", err)
	}
	if err = e.UndoFiles(project, task.ID, 1, "answer"); err != nil || read("answer") != "local draft\n" {
		t.Fatal(err)
	}
	create("answer", "new draft")
	if err = os.Remove(filepath.Join(project, "z.txt")); err != nil {
		t.Fatal(err)
	}
	if err = e.UndoFiles(project, task.ID, 1, ""); err != nil {
		t.Fatal(err)
	}
	if read("answer") != "new draft" || read("z.txt") != "password=xyz123\n" {
		t.Fatal("wrong content")
	}
	if _, err = os.Stat(filepath.Join(project, "new.txt")); !os.IsNotExist(err) {
		t.Fatal("new file still present")
	}
	if info, err := os.Stat(filepath.Join(project, "z.txt")); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("permissions")
	}
	view, err = e.TaskView(project, task.ID)
	if err != nil || len(view.Messages[1].Undone) != 3 {
		t.Fatal(view, err)
	}
	if err = e.UndoFiles(project, task.ID, 1, ""); err == nil {
		t.Fatal("repeated undo")
	}
	if err = e.DeleteTask(project, task.ID); err != nil {
		t.Fatal(err)
	}
	paths, err := e.changePaths(task.ID, 1)
	if err != nil || len(paths) > 0 {
		t.Fatal("orphaned changes", paths, err)
	}
}

func TestUndoRejectsOtherEditsAndSymlinks(t *testing.T) {
	e := engine(t)
	p := t.TempDir()
	root, err := os.OpenRoot(p)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	task := Task{ID: "changed", Request: Request{Project: p}, Messages: []Message{{Role: "user", Text: "edit"}}}
	act := func(a agentAction) { e.applyAction(context.Background(), &task, root, a, map[string]bool{}) }
	act(agentAction{Write: &localWrite{Path: "x", Content: "one"}})
	if _, err := workspace.WriteLocal(root, "x", "external"); err != nil {
		t.Fatal(err)
	}
	act(agentAction{Read: "x"})
	act(agentAction{Write: &localWrite{Path: "x", Content: "two"}})
	if err = e.UndoFiles(p, task.ID, 1, "x"); err == nil {
		t.Fatal("undo would discard intervening edit")
	}
	act(agentAction{Write: &localWrite{Path: "y", Content: "two"}})
	if err = os.Remove(filepath.Join(p, "y")); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink("x", filepath.Join(p, "y")); err != nil {
		t.Fatal(err)
	}
	if err = e.UndoFiles(p, task.ID, 1, "y"); err == nil {
		t.Fatal("symlink undo")
	}
}

func TestContextAndTextOnlyRegeneration(t *testing.T) {
	e := engine(t)
	p := fixture(t)
	task := Task{ID: "memory", Request: Request{Project: p}, Status: "就绪"}
	for i := 0; i < 25; i++ {
		task.Messages = append(task.Messages, Message{Role: "user", Text: "目标 " + strings.Repeat("内容", 200)}, Message{Role: "assistant", Text: "结论 " + strings.Repeat("测试", 200), Files: []string{"answer"}})
	}
	if err := e.save(&task, "done"); err != nil {
		t.Fatal(err)
	}
	h := task.History
	if h.Through == 0 || h.Used > h.Limit || !strings.Contains(h.Summary, "最初目标") || !strings.Contains(h.Summary, "answer") {
		t.Fatal("auto summary", h)
	}
	next, err := e.ChatContext(p, task.ID, true)
	if err != nil || next.Through <= h.Through || next.Used >= h.Used {
		t.Fatal(next, err)
	}
	v, err := e.TaskView(p, task.ID)
	if err != nil || v.MessageOffset != 10 || len(v.Messages) != 40 || v.History.Through != next.Through {
		t.Fatal(err)
	}
	model := newFake(t, `{"write":{"path":"answer","content":"should not run"}}`)
	if err = e.SaveModelSettings(Settings{Endpoint: model.server.URL, Model: "fixture"}, "", false); err != nil {
		t.Fatal(err)
	}
	if err = e.Regenerate(p, task.ID, "", 49); err == nil {
		t.Fatal("stale message count")
	}
	if err = e.Regenerate(p, task.ID, "", 50); err != nil {
		t.Fatal(err)
	}
	e.wg.Wait()
	got, err := e.Task(task.ID)
	if err != nil || len(got.Messages) != 51 || !got.Messages[50].Regenerated || got.Messages[49].Text != task.Messages[49].Text {
		t.Fatal("lost answer", err)
	}
	b, err := os.ReadFile(filepath.Join(p, "answer"))
	if err != nil || string(b) != "local draft\n" {
		t.Fatal("regeneration executed tools")
	}
	var req map[string]any
	requests := model.requests()
	if len(requests) != 1 || json.Unmarshal([]byte(requests[0]), &req) != nil || req["tools"] != nil || !strings.Contains(requests[0], "历史摘要") {
		t.Fatal("wrong regeneration context")
	}
}

func TestChangeSurvivesReopen(t *testing.T) {
	dir := t.TempDir()
	repo, err := workspace.Inspect(fixture(t))
	if err != nil {
		t.Fatal(err)
	}
	project := repo.Path
	e, err := Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	model := newFake(t, `{"read":"answer"}`, `{"write":{"path":"answer","content":"saved answer"}}`, `{"reply":"done"}`)
	if err = e.SaveModelSettings(Settings{Endpoint: model.server.URL, Model: "fixture"}, "", false); err != nil {
		e.Close()
		t.Fatal(err)
	}
	id, err := e.Create(Request{Project: project, Goal: "test"})
	if err != nil {
		e.Close()
		t.Fatal(err)
	}
	e.wg.Wait()
	e.Close()
	e, err = Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	v, err := e.TaskView(project, id)
	if err != nil || len(v.Messages) != 2 || !v.Messages[1].Recorded || v.History.Used == 0 {
		t.Fatalf("missing metadata %v %v", v, err)
	}
	if err = e.UndoFiles(project, id, 1, "answer"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(project, "answer"))
	if err != nil || string(b) != "local draft\n" {
		t.Fatal(err)
	}
}
