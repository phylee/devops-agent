package agent

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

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
