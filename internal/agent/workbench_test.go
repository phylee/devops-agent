package agent

import (
	"devops-agent/internal/workspace"
	"slices"
	"strings"
	"testing"
)

func TestWorkbenchContext(t *testing.T) {
	e := engine(t)
	p, err := workspace.Inspect(fixture(t))
	if err != nil {
		t.Fatal(err)
	}
	paths, err := e.WorkspaceChanges(p.Path)
	if err != nil || !slices.Contains(paths, "answer") {
		t.Fatal(paths, err)
	}
	patch, err := e.WorkspacePatch(p.Path, "answer")
	if err != nil || !strings.Contains(patch, "+local draft") {
		t.Fatal(patch, err)
	}
	f := newFake(t, `{"reply":"done"}`)
	if err = e.SaveModelSettings(Settings{Endpoint: f.server.URL, Model: "test"}, "", false); err != nil {
		t.Fatal(err)
	}
	id, err := e.Create(Request{Project: p.Path, Goal: "inspect @answer", Mode: "read", Files: []string{"answer"}})
	if err != nil {
		t.Fatal(err)
	}
	e.wg.Wait()
	if !strings.Contains(f.requests()[0], "local draft") {
		t.Fatal("reference missing")
	}
	if _, err = e.Handoff("other", id); err == nil {
		t.Fatal("cross project")
	}
	s, err := e.Handoff(p.Path, id)
	if err != nil || !strings.Contains(s, "inspect @answer") {
		t.Fatal(s, err)
	}
	v, err := e.TaskView(p.Path, id)
	if err != nil || v.Mode != "read" || v.Messages[1].Stats == nil {
		t.Fatal(v, err)
	}
}
