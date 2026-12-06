package agent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func jenkinsJSON(r *http.Request, status int, v any) *http.Response {
	b, _ := json.Marshal(v)
	return &http.Response{StatusCode: status, Body: io.NopCloser(bytes.NewReader(b)), Header: make(http.Header), Request: r}
}
func jenkinsText(r *http.Request, text string) *http.Response {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(text)), Header: make(http.Header), Request: r}
}

func TestJenkinsInspectAndRetry(t *testing.T) {
	e := engine(t)
	orig := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = orig })
	sha := strings.Repeat("b", 40)
	image := "sha256:" + strings.Repeat("2", 64)
	latest := int64(42)
	attempts := 0
	build := map[string]any{
		"_class":          "hudson.model.FreeStyleBuild",
		"number":          int64(42),
		"result":          "FAILURE",
		"building":        false,
		"duration":        int64(1500),
		"timestamp":       time.Now().Add(-time.Hour).UnixMilli(),
		"url":             "https://jenkins.local/job/team/job/build/42/",
		"displayName":     "#42",
		"fullDisplayName": "team/build #42",
		"artifacts":       []any{map[string]string{"fileName": "image-" + strings.Replace(image, ":", "-", 1)}},
		"changeSets":      []any{map[string]any{"items": []any{map[string]string{"commitId": sha}}}},
		"actions":         []any{map[string]any{"parameters": []any{map[string]string{"name": "BRANCH", "value": "main"}}}},
	}
	http.DefaultTransport = transportFunc(func(r *http.Request) (*http.Response, error) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/crumbIssuer/api/json"):
			return jenkinsJSON(r, 404, nil), nil
		case strings.HasSuffix(r.URL.Path, "/job/team/job/build/42/api/json"):
			return jenkinsJSON(r, 200, build), nil
		case strings.HasSuffix(r.URL.Path, "/job/team/job/build/api/json"):
			return jenkinsJSON(r, 200, map[string]any{"lastBuild": map[string]int64{"number": latest}}), nil
		case strings.HasSuffix(r.URL.Path, "/job/team/job/build/42/wfapi/describe"):
			return jenkinsJSON(r, 404, nil), nil
		case strings.HasSuffix(r.URL.Path, "/job/team/job/build/42/consoleText"):
			return jenkinsText(r, "start\nERROR: failed to connect to docker daemon\n"), nil
		case strings.HasSuffix(r.URL.Path, "/job/team/job/build/42/retry") && r.Method == "POST":
			attempts++
			return jenkinsJSON(r, 200, nil), nil
		default:
			return nil, fmt.Errorf("unexpected endpoint %s %s", r.Method, r.URL.Path)
		}
	})
	p := Platform{
		CI: CIConfig{Provider: "jenkins", URL: "https://jenkins.local", Job: "team/build", BranchParam: "BRANCH"},
		Environments: []Environment{{
			Name: "staging", Service: "api", Ref: "main", Workflow: "team/deploy", BuildWorkflow: "team/build",
			WindowMinutes: 1, MinRequests: 1, MaxLatency: 1,
		}},
	}
	if err := e.SavePlatform("fixture", p); err != nil {
		t.Fatal(err)
	}
	ci, err := e.InspectCI("fixture", "https://jenkins.local/job/team/job/build/42/")
	if err != nil {
		t.Fatal(err)
	}
	if ci.Run.ID != 42 || ci.Run.Path != "team/build" || ci.Run.Branch != "main" || ci.Run.SHA != sha || ci.Run.Conclusion != "failure" || !ci.Current {
		t.Fatalf("%+v", ci)
	}
	if len(ci.Notes) != 0 || len(ci.Artifacts) != 1 {
		t.Fatalf("%+v", ci)
	}
	if len(ci.Failures) != 1 || !strings.Contains(ci.Failures[0], "疑似基础设施故障") {
		t.Fatalf("failures %+v", ci.Failures)
	}
	if err = e.RetryCI("fixture", "42", sha); err != nil {
		t.Fatal(err)
	}
	if attempts != 1 {
		t.Fatalf("attempts %d", attempts)
	}
	if e.RetryCI("fixture", "42", sha) == nil || attempts != 1 {
		t.Fatal("duplicate retry accepted")
	}
	latest = 43
	if e.RetryCI("fixture", "42", sha) == nil || attempts != 1 {
		t.Fatal("stale build retried")
	}
	if _, err = e.InspectCI("fixture", "https://github.com/other/repo/actions/runs/42"); err == nil {
		t.Fatal("foreign build URL accepted")
	}
	if _, err = e.InspectCI("fixture", "0"); err == nil {
		t.Fatal("invalid build number accepted")
	}
}

func TestJenkinsBuildPath(t *testing.T) {
	job, name, jobURL, n, err := parseJenkinsBuildPath("/job/team/job/repo/job/feature%2Ffoo/8/")
	if err != nil || job != "team/repo/feature/foo" || name != "feature/foo" || jobURL != "/job/team/job/repo/job/feature%2Ffoo" || n != 8 {
		t.Fatalf("%q %q %q %d %v", job, name, jobURL, n, err)
	}
	job, name, jobURL, n, err = parseJenkinsBuildPath("/job/team/job/repo/12")
	if err != nil || job != "team/repo" || name != "repo" || jobURL != "/job/team/job/repo" || n != 12 {
		t.Fatalf("%q %q %q %d %v", job, name, jobURL, n, err)
	}
	if _, _, jobURL, n, err = parseJenkinsBuildPath("/jenkins/job/team/job/repo/12/"); err != nil || jobURL != "/jenkins/job/team/job/repo" || n != 12 {
		t.Fatalf("%q %d %v", jobURL, n, err)
	}
	if !underBase("https://ci.example.com/jenkins", "https://ci.example.com/jenkins/job/x/1/") {
		t.Fatal("context path rejected")
	}
	if underBase("https://ci.example.com/jenkins", "https://ci.example.com/other/job/x/1/") {
		t.Fatal("foreign context path accepted")
	}
	if underBase("https://ci.example.com/jenkins", "https://evil.example.com/jenkins/job/x/1/") {
		t.Fatal("foreign host accepted")
	}
	for _, s := range []string{"/job/team/job/repo/job/main/lastBuild/", "/12/"} {
		if _, _, _, _, err := parseJenkinsBuildPath(s); err == nil {
			t.Fatalf("accepted %q", s)
		}
	}
}

func TestJenkinsMultibranchInspect(t *testing.T) {
	e := engine(t)
	orig := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = orig })
	sha := strings.Repeat("d", 40)
	http.DefaultTransport = transportFunc(func(r *http.Request) (*http.Response, error) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/crumbIssuer/api/json"):
			return jenkinsJSON(r, 404, nil), nil
		case strings.HasSuffix(r.URL.Path, "/job/team/job/repo/job/main/7/api/json"):
			return jenkinsJSON(r, 200, map[string]any{
				"_class": "org.jenkinsci.plugins.workflow.job.WorkflowRun", "number": int64(7),
				"result": "SUCCESS", "building": false, "duration": int64(1000), "timestamp": time.Now().UnixMilli(),
				"url": "https://jenkins.local/job/team/job/repo/job/main/7/", "displayName": "#7",
				"actions": []any{map[string]any{"lastBuiltRevision": map[string]any{"SHA1": sha, "branch": []any{map[string]string{"name": "refs/heads/main"}}}}},
			}), nil
		case strings.HasSuffix(r.URL.Path, "/job/team/job/repo/job/main/api/json"):
			return jenkinsJSON(r, 200, map[string]any{"lastBuild": map[string]int64{"number": 7}}), nil
		default:
			return nil, fmt.Errorf("unexpected endpoint %s %s", r.Method, r.URL.Path)
		}
	})
	p := Platform{CI: CIConfig{Provider: "jenkins", URL: "https://jenkins.local", Job: "team/repo/main", Multibranch: true}}
	if err := e.SavePlatform("fixture", p); err != nil {
		t.Fatal(err)
	}
	ci, err := e.InspectCI("fixture", "https://jenkins.local/job/team/job/repo/job/main/7/")
	if err != nil {
		t.Fatal(err)
	}
	if !ci.Current || ci.Run.Path != "team/repo/main" || ci.Run.Branch != "main" || ci.Run.Conclusion != "success" {
		t.Fatalf("%+v", ci)
	}
}

func TestJenkinsReleaseLifecycle(t *testing.T) {
	e := engine(t)
	orig := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = orig })
	oldDigest := "sha256:" + strings.Repeat("0", 64)
	image := "sha256:" + strings.Repeat("1", 64)
	current := oldDigest
	sha := strings.Repeat("c", 40)
	dispatchQuery := ""
	http.DefaultTransport = transportFunc(func(r *http.Request) (*http.Response, error) {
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
			return jenkinsJSON(r, 200, map[string]any{"status": "success", "data": map[string]any{"result": []any{map[string]any{"metric": labels, "value": []any{time.Now().Unix(), val}}}}}), nil
		case strings.HasSuffix(r.URL.Path, "/crumbIssuer/api/json"):
			return jenkinsJSON(r, 404, nil), nil
		case strings.HasSuffix(r.URL.Path, "/job/team/job/repo/job/main/12/api/json"):
			return jenkinsJSON(r, 200, map[string]any{
				"_class": "org.jenkinsci.plugins.workflow.job.WorkflowRun", "number": int64(12),
				"result": "SUCCESS", "building": false, "duration": int64(60000), "timestamp": time.Now().Add(-2 * time.Hour).UnixMilli(),
				"url": "https://jenkins.local/job/team/job/repo/job/main/12/", "displayName": "#12", "fullDisplayName": "repo » main #12",
				"artifacts": []any{map[string]string{"fileName": "image-" + strings.Replace(image, ":", "-", 1)}},
				"actions":   []any{map[string]any{"lastBuiltRevision": map[string]any{"SHA1": sha, "branch": []any{map[string]string{"name": "refs/heads/main"}}}}},
			}), nil
		case strings.HasSuffix(r.URL.Path, "/job/team/job/repo/job/main/api/json"):
			return jenkinsJSON(r, 200, map[string]any{"lastBuild": map[string]int64{"number": 12}}), nil
		case strings.HasSuffix(r.URL.Path, "/job/team/job/deploy/job/main/buildWithParameters") && r.Method == "POST":
			dispatchQuery = r.URL.RawQuery
			return &http.Response{StatusCode: 201, Body: io.NopCloser(strings.NewReader("")), Header: http.Header{"Location": []string{"https://jenkins.local/queue/item/99/"}}, Request: r}, nil
		case strings.HasSuffix(r.URL.Path, "/queue/item/99/api/json"):
			return jenkinsJSON(r, 200, map[string]any{"id": 99, "url": "https://jenkins.local/queue/item/99/", "executable": map[string]any{"number": 7, "url": "https://jenkins.local/job/team/job/deploy/job/main/7/"}}), nil
		case strings.HasSuffix(r.URL.Path, "/job/team/job/deploy/job/main/7/api/json"):
			return jenkinsJSON(r, 200, map[string]any{
				"_class": "org.jenkinsci.plugins.workflow.job.WorkflowRun", "number": int64(7),
				"result": "SUCCESS", "building": false, "duration": int64(60000), "timestamp": time.Now().Add(-time.Hour).UnixMilli(),
				"url": "https://jenkins.local/job/team/job/deploy/job/main/7/", "displayName": "#7",
			}), nil
		default:
			return nil, fmt.Errorf("unexpected endpoint %s %s", r.Method, r.URL.String())
		}
	})
	env := Environment{
		Name: "staging", Service: "checkout", Workflow: "team/deploy", BuildWorkflow: "team/repo", Ref: "main",
		CurrentDigestQuery: "image", RequestCountQuery: "requests", ErrorRateQuery: "errors", LatencyQuery: "latency", SuccessQuery: "success",
		MinRequests: 50, MaxErrorRate: .01, MaxLatency: .5, MinSuccess: .99, WindowMinutes: 5,
	}
	p := Platform{CI: CIConfig{Provider: "jenkins", URL: "https://jenkins.local", Job: "team/repo/main", Multibranch: true}, Prometheus: "https://metrics.local", Environments: []Environment{env}}
	if err := e.SavePlatform("fixture", p); err != nil {
		t.Fatal(err)
	}
	r, err := e.PrepareRelease("fixture", "staging", "发布", "https://jenkins.local/job/team/job/repo/job/main/12/", image)
	if err != nil {
		t.Fatal(err)
	}
	if r.SourceSHA != sha || r.Previous != oldDigest {
		t.Fatalf("%+v", r)
	}
	if err = e.ApproveRelease(r.ID); err != nil {
		t.Fatal(err)
	}
	values, err := url.ParseQuery(dispatchQuery)
	if err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]string{"operation_id": r.ID, "environment": "staging", "expected_digest": oldDigest, "target_digest": image, "operation": "发布"} {
		if got := values.Get(k); got != want {
			t.Fatalf("param %s = %q, want %q", k, got, want)
		}
	}
	if values.Has("BRANCH") {
		t.Fatal("multibranch dispatch sent a branch parameter")
	}
	current = image
	got, err := e.VerifyRelease(r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != "已验证" || got.RemoteID != 7 || !strings.Contains(got.RunURL, "/job/team/job/deploy/job/main/7/") {
		t.Fatalf("%+v", got)
	}
}

// 模拟发布请求已被 Jenkins 受理但响应丢失：核对时按 operation_id 扫描队列并恢复。
func TestJenkinsReleaseRecovery(t *testing.T) {
	e := engine(t)
	orig := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = orig })
	oldDigest := "sha256:" + strings.Repeat("0", 64)
	image := "sha256:" + strings.Repeat("1", 64)
	current := oldDigest
	sha := strings.Repeat("e", 40)
	operation := ""
	http.DefaultTransport = transportFunc(func(r *http.Request) (*http.Response, error) {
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
			}
			return jenkinsJSON(r, 200, map[string]any{"status": "success", "data": map[string]any{"result": []any{map[string]any{"metric": labels, "value": []any{time.Now().Unix(), val}}}}}), nil
		case strings.HasSuffix(r.URL.Path, "/crumbIssuer/api/json"):
			return jenkinsJSON(r, 404, nil), nil
		case strings.HasSuffix(r.URL.Path, "/job/team/job/repo/job/main/12/api/json"):
			return jenkinsJSON(r, 200, map[string]any{
				"number": int64(12), "result": "SUCCESS", "building": false, "duration": int64(1000), "timestamp": time.Now().Add(-2 * time.Hour).UnixMilli(),
				"url": "https://jenkins.local/job/team/job/repo/job/main/12/", "fullDisplayName": "repo » main #12",
				"artifacts": []any{map[string]string{"fileName": "image-" + strings.Replace(image, ":", "-", 1)}},
				"actions":   []any{map[string]any{"lastBuiltRevision": map[string]any{"SHA1": sha, "branch": []any{map[string]string{"name": "refs/heads/main"}}}}},
			}), nil
		case strings.HasSuffix(r.URL.Path, "/job/team/job/repo/job/main/api/json"):
			return jenkinsJSON(r, 200, map[string]any{"lastBuild": map[string]int64{"number": 12}}), nil
		case strings.HasSuffix(r.URL.Path, "/job/team/job/deploy/job/main/buildWithParameters") && r.Method == "POST":
			operation = r.URL.Query().Get("operation_id")
			return nil, io.ErrUnexpectedEOF
		case strings.HasSuffix(r.URL.Path, "/job/team/job/deploy/job/main/api/json"):
			return jenkinsJSON(r, 200, map[string]any{"builds": []any{}}), nil
		case strings.HasSuffix(r.URL.Path, "/queue/api/json"):
			executable := map[string]any{"number": 7, "url": "https://jenkins.local/job/team/job/deploy/job/main/7/"}
			return jenkinsJSON(r, 200, map[string]any{"items": []any{map[string]any{"id": 99, "url": "https://jenkins.local/queue/item/99/", "executable": executable, "task": map[string]string{"url": "https://jenkins.local/job/team/job/deploy/job/main/"}, "actions": []any{map[string]any{"parameters": []any{map[string]string{"name": "operation_id", "value": operation}}}}}}}), nil
		case strings.HasSuffix(r.URL.Path, "/job/team/job/deploy/job/main/7/api/json"):
			return jenkinsJSON(r, 200, map[string]any{
				"number": int64(7), "result": "SUCCESS", "building": false, "duration": int64(1000), "timestamp": time.Now().Add(-time.Hour).UnixMilli(),
				"url": "https://jenkins.local/job/team/job/deploy/job/main/7/",
			}), nil
		default:
			return nil, fmt.Errorf("unexpected endpoint %s %s", r.Method, r.URL.String())
		}
	})
	env := Environment{
		Name: "staging", Service: "checkout", Workflow: "team/deploy", BuildWorkflow: "team/repo", Ref: "main",
		CurrentDigestQuery: "image", RequestCountQuery: "requests", ErrorRateQuery: "errors", LatencyQuery: "latency", SuccessQuery: "success",
		MinRequests: 50, MaxErrorRate: .01, MaxLatency: .5, MinSuccess: .99, WindowMinutes: 5,
	}
	p := Platform{CI: CIConfig{Provider: "jenkins", URL: "https://jenkins.local", Job: "team/repo/main", Multibranch: true}, Prometheus: "https://metrics.local", Environments: []Environment{env}}
	if err := e.SavePlatform("fixture", p); err != nil {
		t.Fatal(err)
	}
	r, err := e.PrepareRelease("fixture", "staging", "发布", "https://jenkins.local/job/team/job/repo/job/main/12/", image)
	if err != nil {
		t.Fatal(err)
	}
	if e.ApproveRelease(r.ID) == nil {
		t.Fatal("expected lost acknowledgement")
	}
	current = image
	got, err := e.VerifyRelease(r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != "已验证" || got.RemoteID != 7 {
		t.Fatalf("%+v", got)
	}
}

func TestSuggestedJenkinsPlatform(t *testing.T) {
	dir := t.TempDir()
	config := `
platform:
  ci:
    provider: jenkins
    url: https://ci.example.com
    job: team/service/main
    user: bot
    key: devops-agent-jenkins
    multibranch: true
  environments:
    - name: staging
      service: checkout
      ref: main
      buildworkflow: team/service
      workflow: team/service-deploy
      windowminutes: 10
      minrequests: 50
      maxerrorrate: 0.01
      maxlatency: 0.5
      minsuccess: 0.99
`
	if err := os.WriteFile(filepath.Join(dir, ".devops-agent.yaml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := SuggestedPlatform(dir)
	if err != nil {
		t.Fatal(err)
	}
	if p.CI.Provider != "jenkins" || p.CI.URL != "https://ci.example.com" || p.CI.Job != "team/service/main" || !p.CI.Multibranch || len(p.Environments) != 1 || p.Environments[0].BuildWorkflow != "team/service" {
		t.Fatalf("%+v", p)
	}
	if err := engine(t).SavePlatform("yaml", p); err != nil {
		t.Fatal(err)
	}
}

func TestJenkinsPlatformValidation(t *testing.T) {
	e := engine(t)
	env := Environment{Name: "staging", Service: "api", Ref: "main", Workflow: "team/deploy", BuildWorkflow: "team/repo", WindowMinutes: 1, MinRequests: 1, MaxLatency: 1}
	valid := Platform{CI: CIConfig{Provider: "jenkins", URL: "https://jenkins.local", Job: "team/repo/main", Multibranch: true}, Environments: []Environment{env}}
	if err := e.SavePlatform("ok", valid); err != nil {
		t.Fatal(err)
	}
	if p, err := e.Platform("ok"); err != nil || p.CI.Provider != "jenkins" {
		t.Fatalf("%+v %v", p, err)
	}
	if err := e.SavePlatform("unicode", Platform{CI: CIConfig{Provider: "jenkins", URL: "https://jenkins.local", Job: "团队/服务 main"}, Environments: []Environment{env}}); err != nil {
		t.Fatalf("unicode job path rejected: %v", err)
	}
	if err := e.SavePlatform("clear", Platform{Repository: "fixture/test", GitHubKey: "gh", CI: CIConfig{Provider: "jenkins", URL: "https://jenkins.local", Job: "team/repo/main", Multibranch: true}, Environments: []Environment{env}}); err != nil {
		t.Fatal(err)
	}
	cleared, err := e.Platform("clear")
	if err != nil || cleared.Repository != "" || cleared.GitHubKey != "" {
		t.Fatalf("jenkins kept github fields: %+v %v", cleared, err)
	}
	if err := e.SavePlatform("partial", Platform{CI: CIConfig{URL: "https://jenkins.local", Job: "team/repo/main", Multibranch: true}, Environments: []Environment{env}}); err != nil {
		t.Fatal(err)
	}
	partial, err := e.Platform("partial")
	if err != nil || partial.CI.Provider != "jenkins" {
		t.Fatalf("partial jenkins config not detected: %+v %v", partial, err)
	}
	slash := env
	slash.Ref = "feature/foo"
	noBuild := env
	noBuild.BuildWorkflow = ""
	for name, p := range map[string]Platform{
		"未知平台":     {CI: CIConfig{Provider: "gitlab"}},
		"缺少地址":     {CI: CIConfig{Provider: "jenkins", Job: "team/repo"}},
		"非 HTTPS":  {CI: CIConfig{Provider: "jenkins", URL: "http://ci.example.com", Job: "team/repo"}},
		"越界作业路径":   {CI: CIConfig{Provider: "jenkins", URL: "https://ci.example.com", Job: "../escape"}},
		"分支含斜杠":    {CI: CIConfig{Provider: "jenkins", URL: "https://ci.example.com", Job: "team/repo/main", Multibranch: true}, Environments: []Environment{slash}},
		"多分支缺构建作业": {CI: CIConfig{Provider: "jenkins", URL: "https://ci.example.com", Job: "team/repo/main", Multibranch: true}, Environments: []Environment{noBuild}},
		"分支参数冲突":   {CI: CIConfig{Provider: "jenkins", URL: "https://ci.example.com", Job: "team/repo", BranchParam: "operation_id"}, Environments: []Environment{env}},
	} {
		t.Run(name, func(t *testing.T) {
			if err := e.SavePlatform(name, p); err == nil {
				t.Fatal("invalid platform accepted")
			}
		})
	}
}
