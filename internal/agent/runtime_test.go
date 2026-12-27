package agent

import (
	"context"
	"testing"

	"devops-agent/internal/coding"
)

type fakeRuntime struct{ opened []coding.Options }

func (f *fakeRuntime) Capabilities() coding.Capabilities { return coding.Capabilities{Resume: true} }
func (f *fakeRuntime) Open(_ context.Context, o coding.Options) (coding.Session, error) {
	f.opened = append(f.opened, o)
	return f, nil
}
func (f *fakeRuntime) Close() {}
func (f *fakeRuntime) Send(_ context.Context, r coding.Turn) (coding.Result, error) {
	return coding.Result{Text: r.Prompt, Files: []string{"answer"}}, r.Emit(coding.Event{SessionID: "thread-1"})
}

func TestRuntimeResumesWithoutBuiltinModel(t *testing.T) {
	e := engine(t)
	p := fixture(t)
	f := &fakeRuntime{}
	e.runtimes["fake"] = f
	if _, err := e.Create(Request{Project: p, AgentID: "unknown", Goal: "hello"}); err == nil {
		t.Fatal("unknown runtime accepted")
	}
	id, err := e.Create(Request{Project: p, AgentID: "fake", Goal: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	e.wg.Wait()
	if err = e.Send(id, "next"); err != nil {
		t.Fatal(err)
	}
	e.wg.Wait()
	v, err := e.TaskView(f.opened[0].Project, id)
	if err != nil || len(f.opened) != 2 || f.opened[1].SessionID != "thread-1" || v.AgentID != "fake" || len(v.Messages) != 4 || v.Messages[3].Recorded {
		t.Fatalf("%+v %v", v, err)
	}
}
func TestLegacyRuntime(t *testing.T) {
	e := engine(t)
	p := fixture(t)
	task := Task{ID: "old", Request: Request{Project: p}, Messages: []Message{{Role: "user", Text: "legacy"}}}
	if err := put(e.db, "task", task.ID, task); err != nil {
		t.Fatal(err)
	}
	v, err := e.TaskView(p, task.ID)
	if err != nil || v.AgentID != coding.Builtin {
		t.Fatalf("%+v %v", v, err)
	}
}
