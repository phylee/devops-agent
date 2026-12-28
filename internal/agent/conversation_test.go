package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"devops-agent/internal/identity"
	"devops-agent/internal/workspace"
)

func TestDirectEditingConversation(t *testing.T) {
	e := engine(t)
	p := fixture(t)
	if err := os.WriteFile(filepath.Join(p, ".env"), []byte("MARKER=credential-marker-4a82"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := workspace.Git(context.Background(), p, nil, "add", "-f", ".env"); err != nil {
		t.Fatal(err)
	}
	if _, err := workspace.Git(context.Background(), p, nil, "-c", "user.name=Fixture", "-c", "user.email=fixture@localhost", "commit", "-qm", "test credential boundary"); err != nil {
		t.Fatal(err)
	}
	model := newFake(t,
		`{"read":"answer"}`,
		`{"write":{"path":"answer","content":"correct\n"}}`,
		`{"reply":"修复了 answer"}`,
	)
	if err := e.SaveModelSettings(Settings{Endpoint: model.server.URL, Model: "fixture"}, "", false); err != nil {
		t.Fatal(err)
	}
	k, err := e.Create(Request{Project: p, Goal: "fix answer"})
	if err != nil {
		t.Fatal(err)
	}
	e.wg.Wait()
	task, err := e.Task(k)
	if err != nil || task.Status != "就绪" {
		t.Fatalf("%+v %v", task, err)
	}
	if len(task.Messages) != 2 || task.Messages[0].Role != "user" || task.Messages[1].Role != "assistant" {
		t.Fatalf("conversation: %+v", task.Messages)
	}
	if len(task.Messages[1].Files) != 1 || task.Messages[1].Files[0] != "answer" {
		t.Fatalf("changed files: %+v", task.Messages[1].Files)
	}
	if len(task.Messages[1].Steps) != 2 || task.Messages[1].Steps[0].Kind != "read" || task.Messages[1].Steps[1].Kind != "write" {
		t.Fatalf("execution steps: %+v", task.Messages[1].Steps)
	}
	readStep, writeStep := task.Messages[1].Steps[0], task.Messages[1].Steps[1]
	if readStep.Output == "" || writeStep.Output == "" || !strings.Contains(writeStep.Input, "correct") {
		t.Fatalf("step payloads not recorded: %+v", task.Messages[1].Steps)
	}
	b, _ := os.ReadFile(filepath.Join(p, "answer"))
	if string(b) != "correct\n" {
		t.Fatalf("local file not edited: %q", b)
	}
	body := strings.Join(model.requests(), "\n")
	for _, want := range []string{"fix answer", "local draft"} {
		if !strings.Contains(body, want) {
			t.Fatalf("model request missing %q", want)
		}
	}
	ev, _ := e.Events(k, 0)
	encoded, _ := json.Marshal(ev)
	if bytes.Contains(encoded, []byte("credential-marker-4a82")) {
		t.Fatal("credential recorded")
	}
}

func TestConversationKeepsContext(t *testing.T) {
	e := engine(t)
	p := fixture(t)
	model := newFake(t,
		`{"read":"answer"}`,
		`{"write":{"path":"answer","content":"correct\n"}}`,
		`{"reply":"修复了 answer"}`,
	)
	if err := e.SaveModelSettings(Settings{Endpoint: model.server.URL, Model: "fixture"}, "", false); err != nil {
		t.Fatal(err)
	}
	k, err := e.Create(Request{Project: p, Goal: "fix answer"})
	if err != nil {
		t.Fatal(err)
	}
	e.wg.Wait()
	model.push(
		`{"write":{"path":"answer","content":"done\n"}}`,
		`{"reply":"已改为 done"}`,
	)
	if err = e.Send(k, "把内容改成 done"); err != nil {
		t.Fatal(err)
	}
	e.wg.Wait()
	task, err := e.Task(k)
	if err != nil || task.Status != "就绪" || len(task.Messages) != 4 {
		t.Fatalf("%+v %v", task, err)
	}
	if task.Messages[1].Text != "修复了 answer" || task.Messages[2].Text != "把内容改成 done" || task.Messages[3].Text != "已改为 done" {
		t.Fatalf("messages: %+v", task.Messages)
	}
	b, _ := os.ReadFile(filepath.Join(p, "answer"))
	if string(b) != "done\n" {
		t.Fatalf("second turn not applied: %q", b)
	}
	requests := model.requests()
	last := requests[len(requests)-1]
	for _, want := range []string{"fix answer", "修复了 answer", "把内容改成 done"} {
		if !strings.Contains(last, want) {
			t.Fatalf("history missing %q in %s", want, last)
		}
	}
}

func TestResumeConversationAfterRestart(t *testing.T) {
	p, err := workspace.Inspect(fixture(t))
	if err != nil {
		t.Fatal(err)
	}
	data := t.TempDir()
	task := func() Task {
		e, err := Open(data, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer e.Close()
		task := Task{ID: identity.NewID(), Request: Request{Project: p.Path, Goal: "recover fixture"}, Base: p.Head, Status: "运行中",
			Messages: []Message{{Role: "user", Text: "recover fixture", At: identity.Now()}}}
		if err := e.SaveModelSettings(Settings{Endpoint: "http://localhost:1", Model: "unavailable"}, "", false); err != nil {
			t.Fatal(err)
		}
		if err := e.save(&task, "处理中"); err != nil {
			t.Fatal(err)
		}
		return task
	}()
	e, err := Open(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	before, err := e.Task(task.ID)
	if err != nil || before.Status != "待恢复" || len(before.Messages) != 1 {
		t.Fatalf("checkpoint: %+v %v", before, err)
	}
	model := newFake(t,
		`{"read":"answer"}`,
		`{"write":{"path":"answer","content":"recovered\n"}}`,
		`{"reply":"恢复完成"}`,
	)
	if err = e.SaveModelSettings(Settings{Endpoint: model.server.URL, Model: "fixture"}, "", false); err != nil {
		t.Fatal(err)
	}
	if err := e.Resume(task.ID); err != nil {
		t.Fatal(err)
	}
	e.wg.Wait()
	after, err := e.Task(task.ID)
	if err != nil || after.Status != "就绪" || len(after.Messages) != 2 || after.Messages[1].Text != "恢复完成" {
		t.Fatalf("recovery: %+v %v", after, err)
	}
	b, err := os.ReadFile(filepath.Join(p.Path, "answer"))
	if err != nil || string(b) != "recovered\n" {
		t.Fatal("file not recovered", err)
	}
}
