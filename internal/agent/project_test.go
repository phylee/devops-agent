package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"devops-agent/internal/workspace"
)

func TestPlainDirectoryProject(t *testing.T) {
	e := engine(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("plain draft\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := workspace.Inspect(filepath.Join(dir, "notes.txt")); err == nil {
		t.Fatal("普通文件不应被当作项目目录")
	}
	project, err := workspace.Inspect(dir)
	if err != nil {
		t.Fatal(err)
	}
	if project.Git || project.Path != dir || len(project.Files) != 1 || project.Files[0] != "notes.txt" {
		t.Fatalf("plain directory inspect: %+v", project)
	}
	model := newFake(t,
		`{"read":"notes.txt"}`,
		`{"edit":{"path":"notes.txt","line":1,"replace":"plain answer"}}`,
		`{"search":"plain answer"}`,
		`{"reply":"已改成 plain answer。"}`,
	)
	if err := e.SaveModelSettings(Settings{Endpoint: model.server.URL, Model: "test"}, "", false); err != nil {
		t.Fatal(err)
	}
	k, err := e.Create(Request{Project: dir, Goal: "改一下 notes.txt"})
	if err != nil {
		t.Fatal(err)
	}
	e.wg.Wait()
	task, err := e.Task(k)
	if err != nil || task.Status != "就绪" || len(task.Messages) != 2 {
		t.Fatalf("%+v %v", task, err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "notes.txt"))
	if err != nil || string(b) != "plain answer\n" {
		t.Fatalf("plain directory not edited: %q %v", b, err)
	}
	body := strings.Join(model.requests(), "\n")
	if !strings.Contains(body, "版本控制: 无") || !strings.Contains(body, "notes.txt") {
		t.Fatalf("overview missing plain directory info: %s", body)
	}
	steps := task.Messages[1].Steps
	if len(steps) != 3 || !strings.Contains(steps[2].Output, "notes.txt:1:plain answer") {
		t.Fatalf("search fallback: %+v", steps)
	}
}
