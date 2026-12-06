package agent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Simulate a runner accepting a deployment before the client's response is lost.
func TestReleaseRecoveryAndRollback(t *testing.T) {
	e := engine(t)
	orig := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = orig })
	old := "sha256:" + strings.Repeat("0", 64)
	image := "sha256:" + strings.Repeat("1", 64)
	current := old
	key := ""
	dispatches := 0
	sha := strings.Repeat("a", 40)
	http.DefaultTransport = transportFunc(func(r *http.Request) (*http.Response, error) {
		var v any
		switch {
		case r.URL.Host == "metrics.local":
			q := r.URL.Query().Get("query")
			labels := map[string]string{}
			val := "1"
			switch q {
			case "image":
				labels["digest"] = current
			case "requests":
				val = "120"
			case "errors":
				val = "0"
			case "latency":
				val = "0.1"
			case "success":
				val = "1"
			default:
				t.Errorf("unknown query %s", q)
			}
			v = map[string]any{"status": "success", "data": map[string]any{"result": []any{map[string]any{"metric": labels, "value": []any{time.Now().Unix(), val}}}}}
		case strings.HasSuffix(r.URL.Path, "/actions/runs/10"):
			v = Run{ID: 10, Branch: "main", SHA: sha, Path: ".github/workflows/build.yml", Conclusion: "success", Status: "completed"}
		case strings.HasSuffix(r.URL.Path, "/commits/main"):
			v = map[string]string{"sha": sha}
		case strings.HasSuffix(r.URL.Path, "/jobs"):
			v = map[string]any{"jobs": []any{}}
		case strings.HasSuffix(r.URL.Path, "/artifacts"):
			v = map[string]any{"artifacts": []Artifact{{Name: "image-" + strings.Replace(image, ":", "-", 1)}}}
		case strings.HasSuffix(r.URL.Path, "/dispatches"):
			var req struct{ Inputs map[string]string }
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatal(err)
			}
			dispatches++
			key = req.Inputs["operation_id"]
			if current != req.Inputs["expected_digest"] {
				t.Fatal("invalid precondition")
			}
			current = req.Inputs["target_digest"]
			return nil, io.ErrUnexpectedEOF
		case strings.HasSuffix(r.URL.Path, "/deploy.yml/runs"):
			v = map[string]any{"workflow_runs": []Run{{ID: int64(100 + dispatches), Title: "devops-agent " + key, Status: "completed", Conclusion: "success", UpdatedAt: time.Now().Add(-time.Hour).Format(time.RFC3339)}}}
		default:
			return nil, fmt.Errorf("unexpected endpoint %s", r.URL.Path)
		}
		b, _ := json.Marshal(v)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(b)), Header: make(http.Header), Request: r}, nil
	})
	env := Environment{Name: "staging", Service: "checkout", Workflow: "deploy.yml", BuildWorkflow: "build.yml", Ref: "main", CurrentDigestQuery: "image", RequestCountQuery: "requests", ErrorRateQuery: "errors", LatencyQuery: "latency", SuccessQuery: "success", MinRequests: 50, MaxErrorRate: .01, MaxLatency: .5, MinSuccess: .99, WindowMinutes: 5}
	p := Platform{Repository: "fixture/test", Prometheus: "https://metrics.local", Environments: []Environment{env}}
	if err := e.SavePlatform("fixture", p); err != nil {
		t.Fatal(err)
	}
	r, err := e.PrepareRelease("fixture", "staging", "发布", "10", image)
	if err != nil {
		t.Fatal(err)
	}
	expired := r
	expired.ID = id()
	expired.Expires = time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	if err := put(e.db, "release", expired.ID, expired); err != nil {
		t.Fatal(err)
	}
	if e.ApproveRelease(expired.ID) == nil || dispatches != 0 {
		t.Fatal("expired approval dispatched")
	}
	for i := 1; i <= 2; i++ {
		if err = e.ApproveRelease(r.ID); err == nil {
			t.Fatal("expected lost acknowledgement")
		}
		if e.ApproveRelease(r.ID) == nil || dispatches != i {
			t.Fatal("duplicated remote action")
		}
		r, err = e.VerifyRelease(r.ID)
		if err != nil || r.State != "已验证" || r.Health.Digest != current {
			t.Fatalf("%+v %v", r, err)
		}
		if i == 1 {
			r, err = e.PrepareRelease("fixture", "staging", "回退", "", old)
			if err != nil {
				t.Fatal(err)
			}
		}
	}
}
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
	p := Platform{Repository: "local/fixture", Environments: []Environment{{Name: "staging", Service: "api", Ref: "main", Workflow: "deploy.yml", BuildWorkflow: "build.yml", WindowMinutes: 1, MinRequests: 1, MaxLatency: 1}}}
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

func TestRolloutObservationDeadline(t *testing.T) {
	finished := time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)
	env := Environment{WindowMinutes: 5, MinRequests: 50}
	for _, tc := range []struct {
		name    string
		age     time.Duration
		timeout int
		health  Observation
		state   string
	}{
		{"完整窗口前", 4 * time.Minute, 0, Observation{Healthy: true, Digest: "new"}, "观察中"},
		{"流量暂不足", 14 * time.Minute, 0, Observation{Requests: 5, Digest: "new"}, "观察中"},
		{"默认窗口到期", 15 * time.Minute, 0, Observation{Requests: 5, Digest: "new"}, "待人工确认"},
		{"自定义窗口到期", 10 * time.Minute, 10, Observation{Healthy: true, Digest: "old"}, "待人工确认"},
		{"取证恢复", 16 * time.Minute, 0, Observation{Healthy: true, Digest: "new"}, "已验证"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env.ObservationTimeoutMinutes = tc.timeout
			state, reason := assessRollout(env, tc.health, "new", finished.Format(time.RFC3339), finished.Add(tc.age))
			if state != tc.state || (state == "待人工确认" && reason == "") {
				t.Fatalf("%s %s", state, reason)
			}
		})
	}
}
