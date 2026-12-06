package agent

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCIScopes(t *testing.T) {
	for _, s := range []string{"https://github.com/other/repo/actions/runs/4", "-1", "0"} {
		if _, err := parseRun("team/project", s); err == nil {
			t.Fatalf("unexpected run %q", s)
		}
	}
}

func TestCIReportsAndRetry(t *testing.T) {
	e := engine(t)
	orig := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = orig })
	sha := "abc123"
	current := sha
	attempts := 0
	http.DefaultTransport = transportFunc(func(r *http.Request) (*http.Response, error) {
		var v any
		switch {
		case strings.HasSuffix(r.URL.Path, "/runs/42"):
			v = Run{ID: 42, Branch: "main", SHA: sha, Conclusion: "failure", Status: "completed", Path: ".github/workflows/build.yml"}
		case strings.HasSuffix(r.URL.Path, "/commits/main"):
			v = map[string]string{"sha": current}
		case strings.HasSuffix(r.URL.Path, "/jobs"):
			v = map[string]any{"jobs": []any{map[string]any{"id": 14, "name": "unit", "conclusion": "failure", "steps": []any{map[string]string{"name": "test", "conclusion": "failure"}}}}}
		case strings.HasSuffix(r.URL.Path, "/jobs/14/logs"):
			return &http.Response{Request: r, StatusCode: 200, Body: io.NopCloser(strings.NewReader("test start\n##[error] failed to connect to runner"))}, nil
		case strings.HasSuffix(r.URL.Path, "/artifacts"):
			v = map[string]any{"artifacts": []Artifact{}}
		case strings.HasSuffix(r.URL.Path, "/rerun-failed-jobs"):
			attempts++
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		b, _ := json.Marshal(v)
		return &http.Response{Request: r, StatusCode: 200, Body: io.NopCloser(bytes.NewReader(b))}, nil
	})
	p := Platform{Repository: "local/fixture", Environments: []Environment{{Name: "staging", Service: "api", Ref: "main", BuildWorkflow: "build.yml", RequestCountQuery: "requests", WindowMinutes: 1, MinRequests: 1, MaxLatency: 1}}}
	if err := e.SavePlatform("repo", p); err != nil {
		t.Fatal(err)
	}
	ci, err := e.InspectCI("repo", "https://github.com/local/fixture/actions/runs/42")
	if err != nil || len(ci.Failures) != 1 || !strings.Contains(ci.Failures[0], "unit / test · 疑似基础设施故障") {
		t.Fatalf("%+v %v", ci, err)
	}
	current = "new"
	if e.RetryCI("repo", "42", sha) == nil || attempts != 0 {
		t.Fatal("stale commit retried")
	}
	current = sha
	if err = e.RetryCI("repo", "42", sha); err != nil {
		t.Fatal(err)
	}
	if e.RetryCI("repo", "42", sha) == nil || attempts != 1 {
		t.Fatal("retry bound failed")
	}
}
