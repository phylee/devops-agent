package agent

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestPipelineHistoryHeadersReplaceCredentials(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth, key := r.Header.Get("Authorization"), r.Header.Get("X-Key")
		switch r.URL.Path {
		case "/private":
			if auth != "Bearer old" || key != "trigger" {
				t.Error("missing shared credentials")
			}
		case "/history":
			if auth != "" || key != "read" {
				t.Error("history inherited trigger credentials")
			}
		case "/public":
			if auth != "" || key != "" {
				t.Error("empty override inherited credentials")
			}
		}
		fmt.Fprint(w, "[]")
	}))
	defer s.Close()
	c := PipelineConfig{Token: "old", Headers: `{"X-Key":"trigger"}`, TriggerURL: s.URL + "/private", HistoryURL: s.URL + "/private"}
	if _, err := c.history(); err != nil {
		t.Fatal(err)
	}
	c.HistoryURL = s.URL + "/history"
	c.HistoryHeaders = `{"X-Key":"read"}`
	if _, err := c.history(); err != nil {
		t.Fatal(err)
	}
	if _, err := c.request(http.MethodPost, "main"); err != nil {
		t.Fatal(err)
	}
	c.HistoryHeaders = "{}"
	c.HistoryURL = s.URL + "/public"
	if _, err := c.history(); err != nil {
		t.Fatal(err)
	}
}

func TestObservationHeadersPrivateAndScoped(t *testing.T) {
	e := engine(t)
	const secret = "header-private-fixture"
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Key") != secret || r.Header.Get("X-Scope-OrgID") != "team" {
			t.Error("missing observation headers")
		}
		fmt.Fprint(w, `{"status":"success","data":["app"]}`)
	}))
	defer s.Close()
	c := Connection{ID: "logs", Kind: "loki", URL: s.URL, Headers: map[string]string{"X-Key": secret, "x-scope-orgid": "team"}}
	if err := e.SaveObservability("p", ObservabilityInput{Connections: []Connection{c}}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(storedRow(t, e, "platform", "p"), secret) {
		t.Fatal("header leaked to SQLite")
	}
	view, err := e.Observability("p")
	if err != nil || len(view.Connections) != 1 {
		t.Fatal(err)
	}
	got := view.Connections[0]
	if err = got.Test(context.Background()); err != nil {
		t.Fatal(err)
	}
	got.Tenant = "temporary"
	if h := got.authHeaders(); len(h) != 2 || h[http.CanonicalHeaderKey("X-Scope-OrgID")] != "temporary" {
		t.Fatal("tenant override failed")
	}
	if err = e.SaveObservability("p", ObservabilityInput{}); err != nil {
		t.Fatal(err)
	}
	tokens, err := e.readTokens()
	if err != nil || strings.Contains(fmt.Sprint(tokens), secret) {
		t.Fatal("stale header")
	}
}

func TestMCPHTTPHeaderLifecycle(t *testing.T) {
	e := engine(t)
	const secret = "header-test-value"
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return testServer() }, nil)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-API-Key") != secret || r.Header.Get("Authorization") != "Basic abc" {
			t.Error("missing MCP headers")
		}
		handler.ServeHTTP(w, r)
	}))
	defer s.Close()
	cfg, err := e.SaveServer(Server{Name: "headers", URL: s.URL, Transport: "http", Headers: map[string]string{"X-API-Key": secret, "Authorization": "Basic abc"}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(storedRow(t, e, "server", cfg.ID), secret) {
		t.Fatal("header leaked")
	}
	if err = e.Connect(cfg.ID); err != nil {
		t.Fatal(err)
	}
	e.Disconnect(cfg.ID)
	if err = e.RemoveServer(cfg.ID); err != nil {
		t.Fatal(err)
	}
	tokens, err := e.readTokens()
	if err != nil || strings.Contains(fmt.Sprint(tokens), secret) {
		t.Fatal("stale header")
	}
}
func TestHeaderValidation(t *testing.T) {
	for _, h := range []map[string]string{{"X-Token": "foo", "x-token": "bar"}, {"Host": "other"}, {"X-Token": "bad\r\nvalue"}, {"bad name": "test"}, {"authorization": "Bearer other"}} {
		if validateHeaders(h, "legacy") == nil {
			t.Fatal("invalid header accepted")
		}
	}
	if got := maskHeaders("secret and private", map[string]string{"authorization": "Bearer secret", "X-Api-Key": "private"}); strings.Contains(got, "secret") || strings.Contains(got, "private") {
		t.Fatal("unmasked header")
	}
}
