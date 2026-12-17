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
	"testing"

	llm "devops-agent/internal/model"
)

func TestModelConfigLifecycle(t *testing.T) {
	e := engine(t)
	const first = "fixture-key-001"
	const second = "fixture-key-002"
	a, err := e.SaveModel(Model{Name: "本地", Endpoint: "http://localhost:11434/v1", Model: "qwen"}, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if a.ID == "" || a.HasAPIKey {
		t.Fatalf("unexpected model view: %+v", a)
	}
	b, err := e.SaveModel(Model{Name: "远程", Endpoint: "https://model.example/v1", Model: "fixture"}, first, false)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(e.ModelsPath())
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("private config: %v %v", info, err)
	}
	raw, err := os.ReadFile(e.ModelsPath())
	if err != nil || !strings.Contains(string(raw), first) {
		t.Fatal("missing file credential")
	}
	if _, err := os.Stat(filepath.Join(e.Dir, "config", "projects")); err == nil {
		t.Fatal("model settings must not create per-project config")
	}
	models, err := e.Models()
	if err != nil || len(models) != 2 {
		t.Fatalf("models: %v %v", models, err)
	}
	visible, _ := json.Marshal(models)
	if strings.Contains(string(visible), first) {
		t.Fatal("key leaked in model list")
	}
	s, err := e.Settings()
	if err != nil || s.ModelID != a.ID || s.Endpoint != a.Endpoint || s.HasAPIKey {
		t.Fatalf("active model: %+v %v", s, err)
	}
	if err := e.ActivateModel(b.ID); err != nil {
		t.Fatal(err)
	}
	s, err = e.Settings()
	if err != nil || s.ModelID != b.ID || s.Endpoint != b.Endpoint || !s.HasAPIKey || s.Model != "fixture" {
		t.Fatalf("switched model: %+v %v", s, err)
	}
	ctx := context.Background()
	token, err := e.ModelToken(b.ID, b.Endpoint)
	if err != nil || token != first {
		t.Fatal("wrong token for active model", err)
	}
	if token, err = e.ModelToken(a.ID, a.Endpoint); err != nil || token != "" {
		t.Fatal("tokens must not leak across models", err)
	}
	if _, err := e.SaveModel(Model{ID: b.ID, Name: b.Name, Endpoint: "https://other.example/v1", Model: b.Model}, "", false); err == nil {
		t.Fatal("endpoint change without key accepted")
	}
	if _, err = e.SaveModel(Model{ID: b.ID, Name: b.Name, Endpoint: b.Endpoint, Model: b.Model}, second, false); err != nil {
		t.Fatal(err)
	}
	oldTransport := http.DefaultTransport
	defer func() { http.DefaultTransport = oldTransport }()
	http.DefaultTransport = transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Authorization") != "Bearer "+second {
			t.Fatal("wrong Authorization header")
		}
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), second) {
			t.Fatal("key in model context")
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"choices":[{"message":{"content":"ok"}}]}`))}, nil
	})
	if result, err := e.Chat(ctx, Settings{ModelID: b.ID, Endpoint: b.Endpoint, Model: "fixture"}, []llm.ChatMessage{{Role: "system", Content: "system"}, {Role: "user", Content: "hello"}}); err != nil || result != "ok" {
		t.Fatal(result, err)
	}
	http.DefaultTransport = oldTransport
	if err := e.RemoveModel(b.ID); err != nil {
		t.Fatal(err)
	}
	s, err = e.Settings()
	if err != nil || s.ModelID != a.ID || s.Endpoint != a.Endpoint {
		t.Fatalf("fallback after removal: %+v %v", s, err)
	}
	if _, err := e.ModelToken(b.ID, b.Endpoint); err == nil {
		t.Fatal("removed model still usable")
	}
	if _, err := e.SaveModel(Model{ID: a.ID, Name: a.Name, Endpoint: a.Endpoint, Model: a.Model}, "", true); err != nil {
		t.Fatal(err)
	}
}

func TestModelConfigDefaults(t *testing.T) {
	e := engine(t)
	s, err := e.Settings()
	if err != nil || s.Endpoint != "http://localhost:11434/v1" || s.Model != "" || s.HasAPIKey || s.MaxSteps != 24 {
		t.Fatal("unexpected defaults", s, err)
	}
	models, err := e.Models()
	if err != nil || len(models) != 0 {
		t.Fatal("expected no models", models, err)
	}
}

func TestBudgetSetting(t *testing.T) {
	e := engine(t)
	if err := e.SaveBudget(3); err == nil {
		t.Fatal("accepted budget below minimum")
	}
	if err := e.SaveBudget(201); err == nil {
		t.Fatal("accepted budget above maximum")
	}
	if err := e.SaveBudget(48); err != nil {
		t.Fatal(err)
	}
	s, err := e.Settings()
	if err != nil || s.MaxSteps != 48 {
		t.Fatalf("budget not persisted: %+v %v", s, err)
	}
	if _, err := e.SaveModel(Model{Name: "fixture", Endpoint: "http://localhost:11434/v1", Model: "qwen"}, "", false); err != nil {
		t.Fatal(err)
	}
	s, err = e.Settings()
	if err != nil || s.MaxSteps != 48 {
		t.Fatalf("budget lost after model save: %+v %v", s, err)
	}
	if err := e.SaveBudget(24); err != nil {
		t.Fatal(err)
	}
	s, _ = e.Settings()
	if s.MaxSteps != 24 {
		t.Fatalf("budget reset failed: %+v", s)
	}
}

func TestModelKeyReveal(t *testing.T) {
	e := engine(t)
	m, err := e.SaveModel(Model{Name: "with-key", Endpoint: "https://model.example/v1", Model: "fixture"}, "secret-key", false)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := e.ModelKey(m.ID)
	if err != nil || secret != "secret-key" {
		t.Fatalf("reveal %q %v", secret, err)
	}
	plain, err := e.SaveModel(Model{Name: "plain", Endpoint: "https://model.example/v1", Model: "fixture"}, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if secret, err = e.ModelKey(plain.ID); err != nil || secret != "" {
		t.Fatalf("empty key %q %v", secret, err)
	}
	if _, err = e.ModelKey("missing"); err == nil {
		t.Fatal("missing model accepted")
	}
}

func TestConversationModelSelection(t *testing.T) {
	e := engine(t)
	calls := make(chan string, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Model string }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		calls <- body.Model + " " + r.Header.Get("Authorization")
		io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
	}))
	defer srv.Close()
	if err := e.ImportModels(srv.URL, "", "key", []string{"a", "b", "a"}); err != nil {
		t.Fatal(err)
	}
	ms, err := e.Models()
	if err != nil || len(ms) != 2 {
		t.Fatal(ms, err)
	}
	if err = e.ImportModels(srv.URL, ms[0].ID, "", []string{"b", "c"}); err != nil {
		t.Fatal(err)
	}
	ms, _ = e.Models()
	if len(ms) != 3 {
		t.Fatal(ms)
	}
	id, err := e.Create(Request{Project: t.TempDir(), Goal: "first", ModelID: ms[1].ID})
	if err != nil {
		t.Fatal(err)
	}
	e.wg.Wait()
	if err = e.SendWithModel(id, "second", ms[2].ID); err != nil {
		t.Fatal(err)
	}
	e.wg.Wait()
	if len(calls) != 2 || <-calls != "b Bearer key" || <-calls != "c Bearer key" {
		t.Fatal("wrong model or key")
	}
	cfg, _ := e.Settings()
	task, _ := e.Task(id)
	if cfg.Model != "a" || task.Config.Model != "c" {
		t.Fatal(cfg.Model, task.Config.Model)
	}
	if err = e.SendWithModel(id, "invalid", "missing"); err == nil {
		t.Fatal("missing model accepted")
	}
	if _, err = e.ModelList(srv.URL+"/other", ms[0].ID, ""); err == nil || len(calls) != 0 {
		t.Fatal("key reused on changed endpoint")
	}
}
