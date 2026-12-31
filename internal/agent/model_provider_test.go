package agent

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"devops-agent/internal/credential"
	llm "devops-agent/internal/model"
)

func TestProviderGroupingAndEdit(t *testing.T) {
	e := engine(t)
	const url = "https://example.com"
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
		if err := e.SaveProvider("", endpoint, "fixture", []string{"a", "b"}, "b"); err != nil {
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
	legacy := llm.ModelsFile{Active: "two", MaxSteps: 42, Models: []llm.StoredModel{
		{ID: "one", Endpoint: "https://example.org", Model: "a", APIKey: "shared-secret"},
		{ID: "two", Endpoint: "https://example.org", Model: "b", APIKey: "shared-secret"},
	}}
	if err := credential.WritePrivateJSON(e.ModelsPath(), legacy); err != nil {
		t.Fatal(err)
	}
	if err := e.MigrateModels(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(e.ModelsPath())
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
	const endpoint = "http://localhost:12345"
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
	client, err := opts.Client(time.Minute)
	if err != nil || client.Timeout != 9*time.Second {
		t.Fatal(err)
	}
	for _, bad := range []ProviderNetwork{{Proxy: "http://user:pass@localhost:8080"}, {TimeoutSeconds: -1}} {
		if _, err := bad.Client(time.Minute); err == nil {
			t.Fatal("invalid network options accepted")
		}
	}
}

func TestProviderRequiresAPIKey(t *testing.T) {
	e := engine(t)
	const endpoint = "https://example.org"
	for _, key := range []string{"", "  "} {
		if err := e.SaveProvider("", endpoint, key, []string{"a"}, ""); err == nil || err.Error() != "请输入 API Key" {
			t.Fatalf("unexpected save result: %v", err)
		}
		if _, err := e.ModelList(endpoint, "", key); err == nil || err.Error() != "请输入 API Key" {
			t.Fatalf("unexpected list result: %v", err)
		}
	}
}
