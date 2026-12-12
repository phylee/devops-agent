package agent

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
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
