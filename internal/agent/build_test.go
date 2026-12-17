package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	llm "devops-agent/internal/model"
)

func TestTriggerBuildAndHistory(t *testing.T) {
	e := engine(t)
	orig := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = orig })
	dispatched := 0
	http.DefaultTransport = transportFunc(func(r *http.Request) (*http.Response, error) {
		switch {
		case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/dispatches"):
			var body struct {
				Ref    string
				Inputs map[string]string
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if body.Ref != "main" || body.Inputs["VERSION"] != "v1" {
				t.Fatalf("%+v", body)
			}
			dispatched++
			return jenkinsJSON(r, 204, nil), nil
		case strings.HasSuffix(r.URL.Path, "/runs"):
			return jenkinsJSON(r, 200, map[string]any{"workflow_runs": []Run{{ID: 42, Status: "completed", Conclusion: "success"}}}), nil
		case strings.HasSuffix(r.URL.Path, "/crumbIssuer/api/json"):
			return jenkinsJSON(r, 404, nil), nil
		case strings.HasSuffix(r.URL.Path, "/build") && r.Method == "POST":
			dispatched++
			res := jenkinsJSON(r, 201, nil)
			res.Header.Set("Location", "https://ci.example/queue/item/1/")
			return res, nil
		case strings.HasSuffix(r.URL.Path, "/buildWithParameters"):
			if r.URL.Query().Get("BRANCH") != "dev" || r.URL.Query().Get("VERSION") != "v1" {
				t.Fatal(r.URL)
			}
			dispatched++
			return jenkinsJSON(r, 201, nil), nil
		case strings.HasSuffix(r.URL.Path, "/42/consoleText"):
			return jenkinsText(r, "started\nfinished successfully\n"), nil
		default:
			return nil, fmt.Errorf("unexpected %s %s", r.Method, r.URL)
		}
	})
	p := Platform{Repository: "team/app", CI: CIConfig{Provider: "github", Workflow: "build.yml", Ref: "main"}}
	if err := e.SavePlatform("project", p); err != nil {
		t.Fatal(err)
	}
	if _, err := e.TriggerBuild("project", "", map[string]string{"VERSION": "v1"}); err != nil {
		t.Fatal(err)
	}
	runs, err := e.BuildRuns("project")
	if err != nil || len(runs) != 1 || runs[0].ID != 42 {
		t.Fatalf("%+v %v", runs, err)
	}
	p = Platform{CI: CIConfig{Provider: "jenkins", URL: "https://ci.example", Job: "team/app"}}
	if err := e.SavePlatform("project", p); err != nil {
		t.Fatal(err)
	}
	if location, err := e.TriggerBuild("project", "", nil); err != nil || !strings.Contains(location, "queue/item/1") {
		t.Fatalf("%s %v", location, err)
	}
	p.CI.BranchParam = "BRANCH"
	if err := e.SavePlatform("project", p); err != nil {
		t.Fatal(err)
	}
	if _, err := e.TriggerBuild("project", "dev", map[string]string{"VERSION": "v1"}); err != nil {
		t.Fatal(err)
	}
	logs, err := e.BuildLogs("project", "42")
	if err != nil || len(logs) != 1 || !strings.Contains(logs[0].Text, "finished successfully") {
		t.Fatalf("%+v %v", logs, err)
	}
	if dispatched != 3 {
		t.Fatal(dispatched)
	}
}

func TestConcurrentSessionStaleWrite(t *testing.T) {
	e := engine(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "shared.txt"), []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	a := Task{ID: "a", Request: Request{Project: dir}}
	b := Task{ID: "b", Request: Request{Project: dir}}
	act := func(task *Task, name, args string) string {
		var call llm.ChatToolCall
		call.Function.Name = name
		call.Function.Arguments = llm.ToolCallArguments(args)
		action, err := actionFromToolCall(call)
		if err != nil {
			t.Fatal(err)
		}
		return e.applyAction(context.Background(), task, root, action, map[string]bool{})
	}
	act(&a, "read", `{"path":"shared.txt"}`)
	act(&b, "read", `{"path":"shared.txt"}`)
	act(&a, "write", `{"path":"shared.txt","content":"from a"}`)
	result := act(&b, "write", `{"path":"shared.txt","content":"from b"}`)
	if !strings.Contains(result, "重新读取") {
		t.Fatal(result)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "shared.txt"))
	if string(data) != "from a" {
		t.Fatal(string(data))
	}
	act(&b, "read", `{"path":"shared.txt"}`)
	act(&b, "write", `{"path":"shared.txt","content":"merged"}`)
	data, _ = os.ReadFile(filepath.Join(dir, "shared.txt"))
	if string(data) != "merged" {
		t.Fatal(string(data))
	}
}

func TestManifestSnapshotWithoutGit(t *testing.T) {
	dir := t.TempDir()
	writeKubeManifest(t, dir, kubeNew)
	env := Environment{Manifests: []string{kubeManifestFile}}
	plan, err := buildManifestPlan(dir, env, kubeOther)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Files) != 1 || plan.Images[0] != kubeOther {
		t.Fatalf("%+v", plan)
	}
	writeKubeManifest(t, dir, kubeOld)
	restored, err := releaseManifestPlan(dir, Release{ManifestSnapshot: plan.Files}, env, kubeOther)
	if err != nil || restored.Hash != plan.Hash {
		t.Fatalf("snapshot changed: %v", err)
	}
}

func TestManifestImageSelectionAndSnapshotRollback(t *testing.T) {
	f, kubeconfig := newFakeKube(t)
	dir := t.TempDir()
	writeKubeManifest(t, dir, kubeNew)
	e := engine(t)
	if err := e.SavePlatform(dir, Platform{Kubeconfig: kubeconfig, Environments: []Environment{{Name: "staging", Service: "checkout", Manifests: []string{kubeManifestFile}, WindowMinutes: 5}}}); err != nil {
		t.Fatal(err)
	}
	for _, image := range []string{kubeNew, kubeOther} {
		r, err := e.PrepareRelease(dir, "staging", "发布", "", image)
		if err != nil {
			t.Fatal(err)
		}
		if r.Image != image || len(r.ManifestSnapshot) == 0 {
			t.Fatalf("%+v", r)
		}
		if err = e.ApproveRelease(r.ID); err != nil {
			t.Fatal(err)
		}
		got, err := e.VerifyRelease(r.ID)
		if err != nil || got.State != "已验证" {
			t.Fatalf("%+v %v", got, err)
		}
	}
	writeKubeManifest(t, dir, kubeOld)
	back, err := e.PrepareRelease(dir, "staging", "回退", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if back.Image != kubeNew {
		t.Fatalf("%+v", back)
	}
	if err = e.ApproveRelease(back.ID); err != nil {
		t.Fatal(err)
	}
	if f.current != kubeNew {
		t.Fatal(f.current)
	}
}

func TestManifestSidecarImageSelection(t *testing.T) {
	dir := t.TempDir()
	writeKubeManifest(t, dir, kubeOld)
	data, err := os.ReadFile(filepath.Join(dir, kubeManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, []byte("      - name: sidecar\n        image: helper:v1\n")...)
	files := []manifestFile{{Name: kubeManifestFile, Data: data}}
	if _, err := parseManifestFiles(files, Environment{}, kubeNew); err == nil {
		t.Fatal("ambiguous container replacement accepted")
	}
	if _, err := parseManifestFiles(files, Environment{ImageContainer: "missing"}, kubeNew); err == nil {
		t.Fatal("missing container accepted")
	}
	plan, err := parseManifestFiles(files, Environment{ImageContainer: kubeCont}, kubeNew)
	if err != nil {
		t.Fatal(err)
	}
	obj := plan.Documents[0].Object.Object
	if nestedString(obj, "spec", "template", "spec", "containers", 0, "image") != kubeNew {
		t.Fatal("application image not replaced")
	}
	if nestedString(obj, "spec", "template", "spec", "containers", 1, "image") != "helper:v1" {
		t.Fatal("sidecar image was changed")
	}
	plan, err = parseManifestFiles(files, Environment{ImageContainer: "sidecar"}, kubeNew)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Images[0] != kubeNew || plan.Workloads[0].Container != "sidecar" {
		t.Fatal("rollout tracks wrong container")
	}
}

func TestManifestFirstDeployment(t *testing.T) {
	f, _ := newFakeKube(t)
	var exists atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/deployments/"+kubeName) {
			if r.Method == http.MethodGet && !exists.Load() {
				writeJSON(w, 404, map[string]any{"kind": "Status", "apiVersion": "v1", "reason": "NotFound", "code": 404})
				return
			}
			if r.Method == http.MethodPatch && r.URL.Query().Get("dryRun") == "" {
				exists.Store(true)
			}
		}
		f.handle(w, r)
	}))
	defer server.Close()
	e := engine(t)
	dir := t.TempDir()
	writeKubeManifest(t, dir, kubeNew)
	if err := e.SavePlatform(dir, Platform{Kubeconfig: writeKubeconfig(t, server.URL), Environments: []Environment{{Name: "staging", Service: "checkout", Manifests: []string{kubeManifestFile}, WindowMinutes: 5}}}); err != nil {
		t.Fatal(err)
	}
	r, err := e.PrepareRelease(dir, "staging", "发布", "", kubeNew)
	if err != nil {
		t.Fatal(err)
	}
	if r.PreviousImage != "" {
		t.Fatal("expected absent workload")
	}
	if err = e.ApproveRelease(r.ID); err != nil {
		t.Fatal(err)
	}
	got, err := e.VerifyRelease(r.ID)
	if err != nil || got.State != "已验证" {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestMultibranchTriggerAndHistory(t *testing.T) {
	e := engine(t)
	orig := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = orig })
	triggered := false
	http.DefaultTransport = transportFunc(func(r *http.Request) (*http.Response, error) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/crumbIssuer/api/json"):
			return jenkinsJSON(r, 404, nil), nil
		case r.Method == "POST":
			if r.URL.EscapedPath() != "/job/team/job/app/job/feature%252Flogin/build" {
				t.Fatalf("wrong branch URL: %s", r.URL)
			}
			triggered = true
			return jenkinsJSON(r, 201, nil), nil
		case strings.HasSuffix(r.URL.Path, "/api/json"):
			if !strings.Contains(r.URL.Query().Get("tree"), "jobs[name,builds[") {
				t.Fatal(r.URL)
			}
			return jenkinsJSON(r, 200, map[string]any{"jobs": []any{
				map[string]any{"name": "main", "builds": []jenkinsBuild{{Number: 99, Timestamp: 1000, Duration: 9000}}},
				map[string]any{"name": "feature%2Flogin", "builds": []jenkinsBuild{{Number: 1, Timestamp: 2000}}},
			}}), nil
		}
		return nil, fmt.Errorf("unexpected request %s", r.URL)
	})
	p := Platform{CI: CIConfig{Provider: "jenkins", URL: "https://ci.example", Job: "team/app", Multibranch: true}}
	if err := e.SavePlatform("project", p); err != nil {
		t.Fatal(err)
	}
	if _, err := e.TriggerBuild("project", "feature/login", nil); err != nil {
		t.Fatal(err)
	}
	if !triggered {
		t.Fatal("not triggered")
	}
	runs, err := e.BuildRuns("project")
	if err != nil || len(runs) != 2 {
		t.Fatalf("%+v %v", runs, err)
	}
	if runs[0].Branch != "feature/login" || runs[0].ID != 1 || !strings.Contains(runs[0].URL, "feature%252Flogin/1/") {
		t.Fatalf("%+v", runs)
	}
	p.CI.Multibranch = false
	if err := e.SavePlatform("project", p); err != nil {
		t.Fatal(err)
	}
	if _, err := e.TriggerBuild("project", "dev", nil); err == nil {
		t.Fatal("silently discarded branch")
	}
}

func TestBuildHistoryStartTimeDescending(t *testing.T) {
	runs := newestBuildRuns([]Run{
		{ID: 9, CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-03T00:00:00Z"},
		{ID: 10, CreatedAt: "2026-01-02T00:00:00Z"},
		{ID: 11, CreatedAt: "2026-01-02T00:00:00Z"},
	})
	if runs[0].ID != 11 || runs[1].ID != 10 || runs[2].ID != 9 {
		t.Fatal(runs)
	}
}
