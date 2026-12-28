package agent

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNativeTextNeverExecutes(t *testing.T) {
	e := engine(t)
	dir := fixture(t)
	m := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": `{"write":{"path":"example","content":"not a tool"}}`}}}})
	}))
	defer m.Close()
	if err := e.SaveModelSettings(Settings{Endpoint: m.URL, Model: "test"}, "", false); err != nil {
		t.Fatal(err)
	}
	id, err := e.Create(Request{Project: dir, Goal: "example"})
	if err != nil {
		t.Fatal(err)
	}
	e.wg.Wait()
	v, _ := e.Task(id)
	if _, err = os.Stat(filepath.Join(dir, "example")); !os.IsNotExist(err) || v.Status != "就绪" || len(v.Messages[1].Steps) != 0 {
		t.Fatal(v, err)
	}
}
func TestNativeBatchBudget(t *testing.T) {
	e := engine(t)
	dir := fixture(t)
	m := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var calls []any
		for _, p := range []string{"a", "b", "c", "d", "e"} {
			calls = append(calls, map[string]any{"function": map[string]any{"name": "write", "arguments": map[string]string{"path": p, "content": "test"}}})
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"tool_calls": calls}}}})
	}))
	defer m.Close()
	if err := e.SaveModelSettings(Settings{Endpoint: m.URL, Model: "test"}, "", false); err != nil {
		t.Fatal(err)
	}
	if err := e.SaveBudget(4); err != nil {
		t.Fatal(err)
	}
	id, err := e.Create(Request{Project: dir, Goal: "test"})
	if err != nil {
		t.Fatal(err)
	}
	e.wg.Wait()
	v, _ := e.Task(id)
	if v.Status != "就绪" || len(v.Messages[1].Files) != 4 || !strings.Contains(v.Messages[1].Text, "4 次工具") {
		t.Fatal(v)
	}
	if _, err = os.Stat(filepath.Join(dir, "e")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}
