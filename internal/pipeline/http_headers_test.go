package pipeline

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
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
