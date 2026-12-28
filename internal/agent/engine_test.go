package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"devops-agent/internal/workspace"
)

func engine(t *testing.T) *Engine {
	t.Helper()
	e, err := Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.Close)
	return e
}
func fixture(t *testing.T) string {
	t.Helper()
	p := t.TempDir()
	cmd := func(args ...string) {
		t.Helper()
		if _, err := workspace.Git(context.Background(), p, nil, args...); err != nil {
			t.Fatal(err)
		}
	}
	cmd("init", "-q")
	if err := os.WriteFile(filepath.Join(p, "answer"), []byte("wrong\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd("add", "answer")
	cmd("-c", "user.name=Test", "-c", "user.email=test@localhost", "commit", "-qm", "base")
	if err := os.WriteFile(filepath.Join(p, "answer"), []byte("local draft\n"), 0600); err != nil {
		t.Fatal(err)
	}
	return p
}

// fakeModel 按顺序返回预置动作，并记录每次发给模型的请求体。
type fakeModel struct {
	mu      sync.Mutex
	replies []string
	bodies  []string
	server  *httptest.Server
}

func newFake(t *testing.T, replies ...string) *fakeModel {
	t.Helper()
	m := &fakeModel{replies: replies}
	m.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		m.mu.Lock()
		if strings.Contains(string(body), `"tools":[`) {
			m.mu.Unlock()
			http.Error(w, "tools not supported", 400)
			return
		}
		m.bodies = append(m.bodies, string(body))
		reply := `{"reply":"完成"}`
		if len(m.replies) > 0 {
			reply = m.replies[0]
			m.replies = m.replies[1:]
		}
		m.mu.Unlock()
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": reply}}}})
	}))
	t.Cleanup(m.server.Close)
	return m
}

func (m *fakeModel) push(replies ...string) {
	m.mu.Lock()
	m.replies = append(m.replies, replies...)
	m.mu.Unlock()
}

func (m *fakeModel) requests() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.bodies...)
}
