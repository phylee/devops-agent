package agent

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPipelineConnection(t *testing.T) {
	e := engine(t)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			w.WriteHeader(401)
			return
		}
		switch r.Method + " " + r.URL.RequestURI() {
		case "POST /trigger":
			var v map[string]string
			if json.NewDecoder(r.Body).Decode(&v) != nil || v["branch"] != "feature/demo" {
				t.Error("missing branch")
			}
			w.WriteHeader(202)
		case "GET /history?limit=10":
			fmt.Fprint(w, `{"data":{"list":[{"name":"demo","status":"running"}]}}`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer s.Close()
	c := PipelineConfig{TriggerURL: s.URL + "/trigger", Token: "test-token"}
	if e.SavePipeline("A", c) == nil {
		t.Fatal("accepted missing history")
	}
	c.HistoryURL = s.URL + "/history?limit=10"
	if err := e.SavePipeline("A", c); err != nil {
		t.Fatal(err)
	}
	if err := e.TriggerPipeline("A", "feature/demo"); err != nil {
		t.Fatal(err)
	}
	rows, err := e.PipelineHistory("A")
	if err != nil || len(rows) != 1 || rows[0]["status"] != "running" {
		t.Fatal(rows, err)
	}
	if _, err = e.PipelineHistory("B"); err == nil {
		t.Fatal("cross-project connection")
	}
}

func TestPipelineMappingAndFailures(t *testing.T) {
	e := engine(t)
	const branch = "feature/\"quoted"
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-CI") != "private" {
			t.Error("header absent")
		}
		switch r.URL.Path {
		case "/bad":
			fmt.Fprint(w, `{"success":false,"message":"private"}`)
		case "/code":
			fmt.Fprint(w, `{"code":500}`)
		case "/trigger":
			var obj map[string]string
			if json.NewDecoder(r.Body).Decode(&obj) != nil || obj["ref"] != branch {
				t.Error(obj)
			}
			fmt.Fprint(w, `{"result":{"ok":true}}`)
		default:
			fmt.Fprint(w, `{"result":{"rows":[{"build":{"phase":1}}]}}`)
		}
	}))
	defer s.Close()
	c := PipelineConfig{Headers: `{"X-CI":"private"}`, HistoryURL: s.URL, Body: `{"ref":"{{branch}}"}`, ListPath: "result.rows", StatusPath: "build.phase", StatusMap: `{"1":"running"}`}
	for _, path := range []string{"/bad", "/code"} {
		c.TriggerURL = s.URL + path
		if err := e.SavePipeline("a", c); err != nil {
			t.Fatal(err)
		}
		if err := e.TriggerPipeline("a", branch); err == nil || strings.Contains(err.Error(), "private") {
			t.Fatal(err)
		}
	}
	c.TriggerURL = s.URL + "/trigger"
	c.SuccessPath = "result.ok"
	c.SuccessValue = "true"
	if err := e.SavePipeline("a", c); err != nil {
		t.Fatal(err)
	}
	if err := e.TriggerPipeline("a", branch); err != nil {
		t.Fatal(err)
	}
	rows, err := e.PipelineHistory("a")
	if err != nil || len(rows) != 1 || rows[0]["status"] != "running" {
		t.Fatal(rows, err)
	}
	c.Headers = `{"X-CI":"bad\nvalue"}`
	if e.SavePipeline("a", c) == nil {
		t.Fatal("accepted malformed header")
	}
}
