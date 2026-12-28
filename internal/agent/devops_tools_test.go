package agent

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestProjectToolApproval(t *testing.T) {
	e := engine(t)
	var calls atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); w.WriteHeader(202) }))
	defer s.Close()
	d, save, _ := httpPipelineFixture(e)
	if err := save(PipelineConfig{TriggerURL: s.URL + "/start", HistoryURL: s.URL + "/history", Token: "secret-test-header"}); err != nil {
		t.Fatal(err)
	}
	task := &Task{ID: "test", Request: Request{Project: "A", Mode: "read"}}
	out, err := e.devops(t.Context(), task, agentAction{Op: "devops", Args: json.RawMessage(`{"action":"catalog"}`)})
	if err != nil || strings.Contains(out, "secret-test-header") || !strings.Contains(out, d.ID) {
		t.Fatal(out, err)
	}
	a := agentAction{Op: "trigger", Args: json.RawMessage(`{"action":"pipeline","pipeline":"` + d.ID + `","branch":"main"}`)}
	if _, err = e.devops(t.Context(), task, a); err == nil {
		t.Fatal("allowed in read mode")
	}
	task.Mode = "develop"
	if _, err = e.devops(t.Context(), task, a); err == nil || calls.Load() != 0 {
		t.Fatal("unapproved")
	}
	e.live.Store(task.ID, &liveTurn{project: "A"})
	defer e.live.Delete(task.ID)
	done := make(chan error, 1)
	go func() { _, err := e.devops(t.Context(), task, a); done <- err }()
	for range 200 {
		v := Task{ID: task.ID, Request: task.Request}
		e.liveView(&v)
		if v.Approval != nil {
			if err = e.DecideApproval("A", task.ID, v.Approval.ID, true); err != nil {
				t.Fatal(err)
			}
			if err = <-done; err != nil || calls.Load() != 1 {
				t.Fatal(err, calls.Load())
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("missing approval")
}
