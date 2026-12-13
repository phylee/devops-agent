package agent

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestJenkinsQueueIdentity(t *testing.T) {
	e := engine(t)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Errorf("unexpected method %s", r.Method)
		}
		path := r.URL.EscapedPath()
		switch path {
		case "/ci/queue/item/88/api/json":
			fmt.Fprint(w, `{"id":88,"executable":{"number":42,"url":"https://other.invalid/"}}`)
		case "/ci/queue/item/89/api/json":
			fmt.Fprint(w, `{"id":89,"cancelled":true}`)
		case "/ci/queue/item/90/api/json":
			fmt.Fprint(w, `{"id":90}`)
		case "/ci/queue/item/91/api/json":
			fmt.Fprint(w, `{"id":900}`)
		case "/ci/queue/item/92/api/json":
			http.NotFound(w, r)
		case "/ci/job/team/job/app/42/api/json", "/ci/job/team/job/app/job/feature%252Flogin/42/api/json":
			if !strings.Contains(r.URL.Query().Get("tree"), "queueId") {
				t.Error("missing queueId")
			}
			fmt.Fprint(w, `{"number":42,"queueId":88,"result":"SUCCESS","timestamp":1700000000000,"duration":190}`)
		case "/ci/job/team/job/app/api/json":
			if !strings.Contains(r.URL.Query().Get("tree"), "queueId") {
				t.Error("missing queueId in history")
			}
			fmt.Fprint(w, `{"builds":[{"number":42,"queueId":88,"result":"SUCCESS"}]}`)
		case "/ci/job/team/job/app/43/api/json":
			http.NotFound(w, r)
		default:
			t.Errorf("unexpected request: %s", path)
			http.NotFound(w, r)
		}
	}))
	defer s.Close()
	p := Platform{CI: CIConfig{Provider: "jenkins", URL: s.URL + "/ci", Job: "team/app"}}
	if err := e.SavePlatform("p", p); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id, number int64
		state      string
	}{
		{88, 0, "completed"}, {88, 42, "completed"}, {89, 0, "cancelled"}, {90, 0, "queued"}, {92, 0, "missing"}, {93, 43, "starting"},
	} {
		item, err := e.JenkinsQueue("p", tc.id, "main", tc.number)
		if err != nil || item.State != tc.state {
			t.Fatal(tc, item, err)
		}
		if tc.id == 88 && (item.Number != 42 || item.Run == nil || item.Run.QueueID != 88 || item.Run.ID != 42 || item.Run.Conclusion != "success") {
			t.Fatal(item)
		}
	}
	if _, err := e.JenkinsQueue("p", 91, "main", 0); err == nil {
		t.Fatal("accepted wrong queue ID")
	}
	if _, err := e.JenkinsQueue("p", 90, "main", 42); err == nil {
		t.Fatal("accepted another queue's executable")
	}
	rows, err := e.BuildRuns("p")
	if err != nil || len(rows) != 1 || rows[0].QueueID != 88 {
		t.Fatal(rows, err)
	}
	p.CI.Multibranch = true
	if err := e.SavePlatform("p", p); err != nil {
		t.Fatal(err)
	}
	item, err := e.JenkinsQueue("p", 88, "feature/login", 0)
	if err != nil || item.Run == nil || item.Run.Branch != "feature/login" {
		t.Fatal(item, err)
	}
}
