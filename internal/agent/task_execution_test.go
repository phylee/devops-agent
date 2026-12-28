package agent

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestProjectsConverseConcurrently(t *testing.T) {
	e := engine(t)
	a := fixture(t)
	b := fixture(t)
	release := make(chan struct{})
	var mu sync.Mutex
	started := 0
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		started++
		mu.Unlock()
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": `{"reply":"done"}`}}}})
	}))
	defer model.Close()
	if err := e.SaveModelSettings(Settings{Endpoint: model.URL, Model: "test"}, "", false); err != nil {
		t.Fatal(err)
	}
	ka, err := e.Create(Request{Project: a, Goal: "项目 A"})
	if err != nil {
		t.Fatal(err)
	}
	kb, err := e.Create(Request{Project: b, Goal: "项目 B"})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		mu.Lock()
		n := started
		mu.Unlock()
		if n >= 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("conversations are serialized, started=%d", n)
		}
		time.Sleep(20 * time.Millisecond)
	}
	close(release)
	e.wg.Wait()
	ta, err := e.Task(ka)
	if err != nil || ta.Status != "就绪" {
		t.Fatalf("project a: %+v %v", ta, err)
	}
	tb, err := e.Task(kb)
	if err != nil || tb.Status != "就绪" {
		t.Fatalf("project b: %+v %v", tb, err)
	}
	if ta.Project == tb.Project {
		t.Fatal("tasks share a project")
	}
}

func TestLiveStepsAppearWhileRunning(t *testing.T) {
	e := engine(t)
	p := fixture(t)
	release := make(chan struct{})
	var mu sync.Mutex
	calls := 0
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		n := calls
		calls++
		mu.Unlock()
		if n == 0 {
			w.Write([]byte(`{"choices":[{"message":{"tool_calls":[{"function":{"name":"read","arguments":{"path":"answer"}}}]}}]}`))
			return
		}
		reply := ""
		if n > 0 {
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
			reply = `{"reply":"读完了"}`
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": reply}}}})
	}))
	defer model.Close()
	if err := e.SaveModelSettings(Settings{Endpoint: model.URL, Model: "test"}, "", false); err != nil {
		t.Fatal(err)
	}
	k, err := e.Create(Request{Project: p, Goal: "读一下 answer"})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	var live Task
	for time.Now().Before(deadline) {
		live, err = e.Task(k)
		if err == nil && len(live.LiveSteps) == 1 && live.Status == "运行中" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(live.LiveSteps) != 1 || live.LiveSteps[0].Kind != "read" || live.LiveSteps[0].Target != "answer" || !strings.Contains(live.LiveSteps[0].Output, "local draft") {
		t.Fatalf("live step not visible while running: %+v %v", live, err)
	}
	close(release)
	e.wg.Wait()
	done, err := e.Task(k)
	if err != nil || len(done.LiveSteps) != 0 || len(done.Messages) != 2 || len(done.Messages[1].Steps) != 1 {
		t.Fatalf("final step handoff: %+v %v", done, err)
	}
	if got := done.Messages[1].Steps[0]; got.Output == "" || got.Input != "" {
		t.Fatalf("step result not persisted: %+v", got)
	}
}

func TestBudgetControlsTurnSteps(t *testing.T) {
	e := engine(t)
	p := fixture(t)
	model := newFake(t,
		`{"list":"."}`, `{"list":"."}`, `{"list":"."}`, `{"list":"."}`,
	)
	if err := e.SaveModelSettings(Settings{Endpoint: model.server.URL, Model: "test"}, "", false); err != nil {
		t.Fatal(err)
	}
	if err := e.SaveBudget(4); err != nil {
		t.Fatal(err)
	}
	k, err := e.Create(Request{Project: p, Goal: "看看目录"})
	if err != nil {
		t.Fatal(err)
	}
	e.wg.Wait()
	task, err := e.Task(k)
	if err != nil || task.Status != "就绪" || len(task.Messages) != 2 {
		t.Fatalf("%+v %v", task, err)
	}
	if !strings.Contains(task.Messages[1].Text, "4 次工具调用上限") {
		t.Fatalf("budget not applied: %q", task.Messages[1].Text)
	}
	if len(task.Messages[1].Steps) != 4 {
		t.Fatalf("expected 4 steps, got %d", len(task.Messages[1].Steps))
	}
}

func TestSameProjectConversationsRunConcurrently(t *testing.T) {
	e := engine(t)
	a := fixture(t)
	b := a
	release := make(chan struct{})
	var mu sync.Mutex
	started := 0
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		started++
		mu.Unlock()
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": `{"reply":"done"}`}}}})
	}))
	defer model.Close()
	if err := e.SaveModelSettings(Settings{Endpoint: model.URL, Model: "test"}, "", false); err != nil {
		t.Fatal(err)
	}
	ka, err := e.Create(Request{Project: a, Goal: "项目 A"})
	if err != nil {
		t.Fatal(err)
	}
	kb, err := e.Create(Request{Project: b, Goal: "项目 B"})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		mu.Lock()
		n := started
		mu.Unlock()
		if n >= 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("conversations are serialized, started=%d", n)
		}
		time.Sleep(20 * time.Millisecond)
	}
	close(release)
	e.wg.Wait()
	ta, err := e.Task(ka)
	if err != nil || ta.Status != "就绪" {
		t.Fatalf("project a: %+v %v", ta, err)
	}
	tb, err := e.Task(kb)
	if err != nil || tb.Status != "就绪" {
		t.Fatalf("project b: %+v %v", tb, err)
	}
	if ta.Project != tb.Project || ta.ID == tb.ID {
		t.Fatal("expected independent conversations in the same project")
	}
}
