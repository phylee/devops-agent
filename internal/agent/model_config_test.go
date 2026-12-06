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
	info, err := os.Stat(e.modelsPath())
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("private config: %v %v", info, err)
	}
	raw, err := os.ReadFile(e.modelsPath())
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
	token, err := e.modelToken(ctx, b.ID, b.Endpoint)
	if err != nil || token != first {
		t.Fatal("wrong token for active model", err)
	}
	if token, err = e.modelToken(ctx, a.ID, a.Endpoint); err != nil || token != "" {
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
	if result, err := e.chat(ctx, Settings{ModelID: b.ID, Endpoint: b.Endpoint, Model: "fixture"}, []chatMessage{{Role: "system", Content: "system"}, {Role: "user", Content: "hello"}}); err != nil || result != "ok" {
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
	if _, err := e.modelToken(ctx, b.ID, b.Endpoint); err == nil {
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

func TestModelConfigMigratesLegacyProjectFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "config", "projects"), 0700); err != nil {
		t.Fatal(err)
	}
	legacy := `{"settings":{"Endpoint":"https://legacy.example/v1","Model":"legacy","Remote":true,"MaxSteps":4},"apiKey":"legacy-key"}`
	if err := os.WriteFile(filepath.Join(dir, "config", "projects", "legacy.json"), []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	e, err := Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	s, err := e.Settings()
	if err != nil || s.Endpoint != "https://legacy.example/v1" || s.Model != "legacy" || !s.HasAPIKey {
		t.Fatal("legacy model config not migrated", s, err)
	}
	info, err := os.Stat(filepath.Join(dir, "config", "models.json"))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("migrated config permission: %v %v", info, err)
	}
}

func TestModelConfigMigratesSingleModelFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "config"), 0700); err != nil {
		t.Fatal(err)
	}
	legacy := `{"Endpoint":"https://single.example/v1","Model":"solo","Remote":true,"apiKey":"single-key"}`
	if err := os.WriteFile(filepath.Join(dir, "config", "model.json"), []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	e, err := Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	models, err := e.Models()
	if err != nil || len(models) != 1 || models[0].Endpoint != "https://single.example/v1" || !models[0].HasAPIKey {
		t.Fatal("single model not migrated", models, err)
	}
	s, err := e.Settings()
	if err != nil || s.ModelID != models[0].ID {
		t.Fatal("migrated model not active", s, err)
	}
}

func TestModelListFetchesEndpointModels(t *testing.T) {
	e := engine(t)
	auth := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		if r.URL.Path != "/v1/models" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"data":[{"id":"model-b"},{"id":"model-a"}]}`)
	}))
	defer srv.Close()
	ids, err := e.ModelList(srv.URL+"/v1", "", "typed-key")
	if err != nil || len(ids) != 2 || ids[0] != "model-a" || ids[1] != "model-b" || auth != "Bearer typed-key" {
		t.Fatalf("models %v err %v auth %q", ids, err, auth)
	}
	m, err := e.SaveModel(Model{Name: "saved", Endpoint: srv.URL + "/v1", Model: "model-a"}, "saved-key", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = e.ModelList(srv.URL+"/v1", m.ID, ""); err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer saved-key" {
		t.Fatalf("saved key not reused: %q", auth)
	}
	if _, err = e.ModelList("http://example.com/v1", "", ""); err == nil {
		t.Fatal("remote http endpoint accepted")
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
