package agent

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	ciapi "devops-agent/internal/ci"
	pipelines "devops-agent/internal/pipeline"
)

func TestDraftConnectionChecksReadOnly(t *testing.T) {
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	calls := 0
	http.DefaultTransport = transportFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method != http.MethodGet {
			t.Fatalf("unexpected %s", r.Method)
		}
		switch r.URL.Path {
		case "/repos/team/app/actions/workflows/ci.yml":
			if r.Header.Get("Authorization") != "Bearer gh-test" {
				t.Fatal("missing token")
			}
			return jenkinsJSON(r, 200, map[string]string{"state": "active"}), nil
		case "/job/folder/job/app/api/json":
			user, token, _ := r.BasicAuth()
			if user != "ci" || token != "jenkins-test" {
				t.Fatal("basic auth missing")
			}
			if strings.Contains(r.URL.Query().Get("tree"), "jobs[") {
				return jenkinsText(r, `{"jobs":[{"name":"main"}]}`), nil
			}
			return jenkinsText(r, `{"buildable":true,"property":[{"parameterDefinitions":[{"name":"BRANCH"}]}]}`), nil
		case "/history":
			if r.Header.Get("X-Test") != "fixture" {
				t.Fatal("missing custom header")
			}
			return jenkinsText(r, `{"result":{"rows":[{"status":"running"}]}}`), nil
		default:
			return nil, fmt.Errorf("unexpected endpoint: %s", r.URL.Path)
		}
	})
	if _, err := ciapi.TestCI(CIDraft{Repository: "team/app", GitHubToken: "gh-test", CI: CIConfig{Provider: "github", Workflow: "ci.yml"}}); err != nil {
		t.Fatal(err)
	}
	draft := CIDraft{CI: CIConfig{Provider: "jenkins", URL: "https://ci.example", Job: "folder/app", User: "ci", Token: "jenkins-test", BranchParam: "BRANCH"}}
	if _, err := ciapi.TestCI(draft); err != nil {
		t.Fatal(err)
	}
	draft.CI.BranchParam = "WRONG"
	if _, err := ciapi.TestCI(draft); err == nil {
		t.Fatal("accepted missing parameter")
	}
	draft.CI.Multibranch = true
	if _, err := ciapi.TestCI(draft); err != nil {
		t.Fatal(err)
	}
	pipeline := PipelineConfig{TriggerURL: "https://example.org/trigger", HistoryURL: "https://example.org/history", Headers: `{"X-Test":"fixture"}`, ListPath: "result.rows"}
	if result, err := pipelines.TestPipeline(pipeline); err != nil || !strings.Contains(result, "1 条") {
		t.Fatal(result, err)
	}
	pipeline.ListPath = "result.wrong"
	if _, err := pipelines.TestPipeline(pipeline); err == nil {
		t.Fatal("accepted wrong path")
	}
	pipeline.Body = "bad"
	if _, err := pipelines.TestPipeline(pipeline); err == nil || calls != 6 {
		t.Fatal("expected local validation", err, calls)
	}
}
