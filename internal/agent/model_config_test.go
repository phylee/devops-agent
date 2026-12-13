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
	"time"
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
	token, err := e.modelToken(b.ID, b.Endpoint)
	if err != nil || token != first {
		t.Fatal("wrong token for active model", err)
	}
	if token, err = e.modelToken(a.ID, a.Endpoint); err != nil || token != "" {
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
	if _, err := e.modelToken(b.ID, b.Endpoint); err == nil {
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

func TestProviderGroupingAndEdit(t *testing.T) {
	e := engine(t)
	const url = "https://example.com/v1"
	if err := e.ImportModels(url, "", "first", []string{"a", "b"}); err != nil {
		t.Fatal(err)
	}
	if err := e.ImportModels(url+"/", "", "second", []string{"a"}); err != nil {
		t.Fatal(err)
	}
	groups, err := e.ModelProviders()
	if err != nil || len(groups) != 2 || len(groups[0].Models) != 2 {
		t.Fatal(groups, err)
	}
	providerID := groups[0].ID
	keep := groups[0].Models[1].ID
	if err = e.ActivateModel(keep); err != nil {
		t.Fatal(err)
	}
	if err = e.SaveProvider(groups[0].ID, url, "", []string{"b", "c", "c"}, ""); err != nil {
		t.Fatal(err)
	}
	cfg, _ := e.Settings()
	groups, _ = e.ModelProviders()
	if cfg.ModelID != keep || len(groups) != 2 || groups[0].ID != providerID {
		t.Fatal(cfg, groups)
	}
	for _, g := range groups {
		if g.ID == providerID {
			if len(g.Models) != 2 || g.Models[1].Model != "c" {
				t.Fatal(g)
			}
			if k, _ := e.ModelKey(g.Models[1].ID); k != "first" {
				t.Fatal("wrong key")
			}
		}
	}
	if err = e.RemoveProvider(keep); err != nil {
		t.Fatal(err)
	}
	groups, _ = e.ModelProviders()
	cfg, _ = e.Settings()
	if len(groups) != 1 || cfg.ModelID != groups[0].Models[0].ID {
		t.Fatal(groups, cfg)
	}
}

func TestProviderDefaultSelection(t *testing.T) {
	e := engine(t)
	for _, endpoint := range []string{"https://one.example", "https://two.example"} {
		if err := e.SaveProvider("", endpoint, "", []string{"a", "b"}, "b"); err != nil {
			t.Fatal(err)
		}
	}
	cfg, _ := e.Settings()
	if cfg.Endpoint != "https://two.example" || cfg.Model != "b" {
		t.Fatal(cfg)
	}
	if err := e.SaveProvider(cfg.ModelID, cfg.Endpoint, "", []string{"a"}, "b"); err == nil {
		t.Fatal("unselected default accepted")
	}
	after, _ := e.Settings()
	if after.ModelID != cfg.ModelID {
		t.Fatal(after)
	}
}

func TestProviderDiskMigration(t *testing.T) {
	e := engine(t)
	legacy := modelsFile{Active: "two", MaxSteps: 42, Models: []storedModel{
		{ID: "one", Endpoint: "https://example.org", Model: "a", APIKey: "shared-secret"},
		{ID: "two", Endpoint: "https://example.org", Model: "b", APIKey: "shared-secret"},
	}}
	if err := writePrivateJSON(e.modelsPath(), legacy); err != nil {
		t.Fatal(err)
	}
	if err := e.migrateModels(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(e.modelsPath())
	if err != nil || strings.Count(string(b), "shared-secret") != 1 {
		t.Fatal("expected one key", err)
	}
	providers, err := e.ModelProviders()
	if err != nil || len(providers) != 1 {
		t.Fatal(providers, err)
	}
	id := providers[0].ID
	if err = e.SaveNamedProvider(id, "https://example.org", "", []string{"b"}, "", "work"); err != nil {
		t.Fatal(err)
	}
	providers, err = e.ModelProviders()
	if err != nil || providers[0].ID != id || providers[0].Name != "work" {
		t.Fatal(providers, err)
	}
	s, err := e.Settings()
	if err != nil || s.ModelID != "two" || s.MaxSteps != 42 {
		t.Fatal(s, err)
	}
}

func TestProviderNetworkOptions(t *testing.T) {
	e := engine(t)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Host != "localhost:12345" || r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("wrong proxy request")
		}
		io.WriteString(w, `{"data":[{"id":"local"}]}`)
	}))
	defer proxy.Close()
	opts := ProviderNetwork{Proxy: proxy.URL, TimeoutSeconds: 9}
	const endpoint = "http://localhost:12345/v1"
	if err := e.ConfigureProvider("", endpoint, "fixture", []string{"local"}, "local", "Test", opts); err != nil {
		t.Fatal(err)
	}
	ps, err := e.ModelProviders()
	if err != nil || ps[0].Network != opts {
		t.Fatal(ps, err)
	}
	ids, err := e.FetchModels(endpoint, ps[0].ID, "", ps[0].Network)
	if err != nil || len(ids) != 1 {
		t.Fatal(ids, err)
	}
	client, err := opts.client(time.Minute)
	if err != nil || client.Timeout != 9*time.Second {
		t.Fatal(err)
	}
	for _, bad := range []ProviderNetwork{{Proxy: "http://user:pass@localhost:8080"}, {TimeoutSeconds: -1}} {
		if _, err := bad.client(time.Minute); err == nil {
			t.Fatal("invalid network options accepted")
		}
	}
}
