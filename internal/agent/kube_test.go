package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	kubeOld          = "ghcr.io/acme/checkout@sha256:" + "0000000000000000000000000000000000000000000000000000000000000000"
	kubeNew          = "ghcr.io/acme/checkout@sha256:" + "1111111111111111111111111111111111111111111111111111111111111111"
	kubeOther        = "ghcr.io/acme/checkout@sha256:" + "2222222222222222222222222222222222222222222222222222222222222222"
	kubeNS           = "shop"
	kubeName         = "checkout"
	kubeCont         = "checkout"
	kubeManifestFile = "deploy.yaml"
)

type fakeKube struct {
	t          *testing.T
	server     *httptest.Server
	mu         sync.Mutex
	current    string
	generation int64
	dryRuns    int
	applies    int
	objects    map[string]map[string]any
}

func newFakeKube(t *testing.T) (*fakeKube, string) {
	t.Helper()
	f := &fakeKube{t: t, current: kubeOld, generation: 1, objects: map[string]map[string]any{}}
	f.server = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.server.Close)
	return f, writeKubeconfig(t, f.server.URL)
}

func writeKubeconfig(t *testing.T, server string) string {
	t.Helper()
	cfg := fmt.Sprintf(`apiVersion: v1
kind: Config
clusters:
- name: test
  cluster:
    server: %s
contexts:
- name: test
  context:
    cluster: test
    user: test
    namespace: %s
current-context: test
users:
- name: test
  user:
    token: test
`, server, kubeNS)
	path := filepath.Join(t.TempDir(), "kubeconfig")
	if err := os.WriteFile(path, []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func (f *fakeKube) deployment() map[string]any {
	return map[string]any{
		"apiVersion": "apps/v1",
		"kind":       "Deployment",
		"metadata": map[string]any{
			"name": kubeName, "namespace": kubeNS, "generation": f.generation,
			"resourceVersion": "1", "uid": "deployment-uid",
		},
		"spec": map[string]any{
			"replicas": int64(1),
			"selector": map[string]any{"matchLabels": map[string]any{"app": kubeName}},
			"template": map[string]any{
				"metadata": map[string]any{"labels": map[string]any{"app": kubeName}},
				"spec": map[string]any{"containers": []any{map[string]any{
					"name": kubeCont, "image": f.current,
				}}},
			},
		},
		"status": map[string]any{
			"observedGeneration": f.generation, "replicas": int64(1), "updatedReplicas": int64(1),
			"readyReplicas": int64(1), "availableReplicas": int64(1), "unavailableReplicas": int64(0),
			"conditions": []any{map[string]any{"type": "Progressing", "status": "True", "reason": "NewReplicaSetAvailable"}},
		},
	}
}

func (f *fakeKube) digestFromCurrent() string {
	if i := strings.Index(f.current, "@"); i >= 0 {
		return f.current[i+1:]
	}
	return ""
}

func (f *fakeKube) pods() map[string]any {
	imageID := strings.TrimPrefix(f.current, "@")
	if i := strings.Index(f.current, "@"); i >= 0 {
		imageID = "docker-pullable://" + f.current[:i] + f.current[i:]
	}
	return map[string]any{
		"apiVersion": "v1", "kind": "PodList",
		"items": []any{map[string]any{
			"metadata": map[string]any{
				"name": "checkout-abc", "namespace": kubeNS,
				"labels": map[string]any{"app": kubeName},
			},
			"spec": map[string]any{"containers": []any{map[string]any{"name": kubeCont, "image": f.current}}},
			"status": map[string]any{
				"phase": "Running",
				"containerStatuses": []any{map[string]any{
					"name": kubeCont, "image": f.current, "imageID": imageID,
					"ready": true, "state": map[string]any{"running": map[string]any{}},
				}},
			},
		}},
	}
}

func (f *fakeKube) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	path := r.URL.Path
	switch {
	case path == "/version":
		writeJSON(w, 200, map[string]any{"major": "1", "minor": "35", "gitVersion": "v1.35.0"})
	case path == "/api":
		writeJSON(w, 200, map[string]any{"kind": "APIVersions", "versions": []string{"v1"}})
	case path == "/apis":
		writeJSON(w, 200, map[string]any{"kind": "APIGroupList", "groups": []any{
			map[string]any{"name": "apps", "versions": []any{map[string]string{"groupVersion": "apps/v1", "version": "v1"}}, "preferredVersion": map[string]string{"groupVersion": "apps/v1", "version": "v1"}},
			map[string]any{"name": "batch", "versions": []any{map[string]string{"groupVersion": "batch/v1", "version": "v1"}}, "preferredVersion": map[string]string{"groupVersion": "batch/v1", "version": "v1"}},
		}})
	case path == "/api/v1":
		writeJSON(w, 200, map[string]any{"kind": "APIResourceList", "groupVersion": "v1", "resources": []any{
			map[string]any{"name": "pods", "namespaced": true, "kind": "Pod", "verbs": []string{"get", "list", "patch"}},
			map[string]any{"name": "namespaces", "namespaced": false, "kind": "Namespace", "verbs": []string{"get", "list"}},
			map[string]any{"name": "services", "namespaced": true, "kind": "Service", "verbs": []string{"get", "patch"}},
			map[string]any{"name": "configmaps", "namespaced": true, "kind": "ConfigMap", "verbs": []string{"get", "patch"}},
		}})
	case path == "/apis/apps/v1":
		writeJSON(w, 200, map[string]any{"kind": "APIResourceList", "groupVersion": "apps/v1", "resources": []any{
			map[string]any{"name": "deployments", "namespaced": true, "kind": "Deployment", "verbs": []string{"get", "patch"}},
			map[string]any{"name": "statefulsets", "namespaced": true, "kind": "StatefulSet", "verbs": []string{"get", "patch"}},
		}})
	case path == "/apis/batch/v1":
		writeJSON(w, 200, map[string]any{"kind": "APIResourceList", "groupVersion": "batch/v1", "resources": []any{
			map[string]any{"name": "jobs", "namespaced": true, "kind": "Job", "verbs": []string{"get", "patch"}},
			map[string]any{"name": "cronjobs", "namespaced": true, "kind": "CronJob", "verbs": []string{"get", "patch"}},
		}})
	case path == "/api/v1/namespaces":
		writeJSON(w, 200, map[string]any{"kind": "NamespaceList", "apiVersion": "v1", "items": []any{
			map[string]any{"metadata": map[string]any{"name": kubeNS}},
		}})
	case strings.HasSuffix(path, "/pods"):
		writeJSON(w, 200, f.pods())
	case strings.Contains(path, "/deployments/"+kubeName) && strings.Contains(path, "/namespaces/"+kubeNS):
		if r.Method == http.MethodGet {
			writeJSON(w, 200, f.deployment())
			return
		}
		if r.Method != http.MethodPatch {
			http.Error(w, "method", 405)
			return
		}
		f.patch(r)
		writeJSON(w, 200, f.deployment())
	default:
		writeJSON(w, 404, map[string]any{"kind": "Status", "apiVersion": "v1", "status": "Failure", "message": "not found " + path, "reason": "NotFound", "code": 404})
	}
}

func (f *fakeKube) patch(r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	var obj map[string]any
	if err := json.Unmarshal(b, &obj); err != nil {
		f.t.Errorf("patch body: %v", err)
		return
	}
	image := nestedString(obj, "spec", "template", "spec", "containers", 0, "image")
	if image == "" {
		// apply 请求体是完整对象，strategic merge 也是相同路径。
		image = nestedString(obj, "spec", "template", "spec", "containers", 0, "image")
	}
	dry := r.URL.Query().Get("dryRun") != "" || strings.Contains(r.URL.Query().Get("dryRun"), "All")
	if dry {
		f.dryRuns++
		return
	}
	if image != "" {
		f.current = image
		f.generation++
	}
	f.applies++
}

func nestedString(obj map[string]any, path ...any) string {
	var cur any = obj
	for _, part := range path {
		switch key := part.(type) {
		case string:
			m, ok := cur.(map[string]any)
			if !ok {
				return ""
			}
			cur = m[key]
		case int:
			list, ok := cur.([]any)
			if !ok || key < 0 || key >= len(list) {
				return ""
			}
			cur = list[key]
		}
	}
	s, _ := cur.(string)
	return s
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func TestKubeImageReleaseRollbackAndStaleApproval(t *testing.T) {
	f, kubeconfig := newFakeKube(t)
	project := t.TempDir()
	e := engine(t)
	p := Platform{Kubeconfig: kubeconfig, Environments: []Environment{{
		Name: "staging", Service: "checkout", Namespace: kubeNS, WorkloadKind: "Deployment",
		Workload: kubeName, Container: kubeCont, WindowMinutes: 5, MinRequests: 1, MaxLatency: 1,
	}}}
	if err := e.SavePlatform(project, p); err != nil {
		t.Fatal(err)
	}
	r, err := e.PrepareRelease(project, "staging", "发布", "", kubeNew)
	if err != nil {
		t.Fatal(err)
	}
	if r.Mode != "镜像" || r.Digest != imageDigest(kubeNew) || r.PreviousImage != kubeOld || r.Namespace != kubeNS {
		t.Fatalf("%+v", r)
	}
	expired := r
	expired.ID = id()
	expired.Expires = time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	if err := put(e.db, "release", expired.ID, expired); err != nil {
		t.Fatal(err)
	}
	if e.ApproveRelease(expired.ID) == nil || f.applies != 0 {
		t.Fatal("expired approval applied")
	}
	if err := e.ApproveRelease(r.ID); err != nil {
		t.Fatal(err)
	}
	if f.applies != 1 || f.current != kubeNew {
		t.Fatalf("applies=%d current=%s", f.applies, f.current)
	}
	if err := e.ApproveRelease(r.ID); err == nil || f.applies != 1 {
		t.Fatal("duplicate approval applied")
	}
	got, err := e.VerifyRelease(r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != "已验证" || got.Rollout.Image != kubeNew {
		t.Fatalf("%+v", got)
	}

	// 回退到引入当前版本之前的镜像；只有完整摘要可作为目标。
	back, err := e.PrepareRelease(project, "staging", "回退", "", kubeOld)
	if err != nil {
		t.Fatal(err)
	}
	if back.Mode != "镜像" || back.PreviousImage != kubeNew {
		t.Fatalf("%+v", back)
	}
	if err := e.ApproveRelease(back.ID); err != nil {
		t.Fatal(err)
	}
	got, err = e.VerifyRelease(back.ID)
	if err != nil || got.State != "已验证" || f.current != kubeOld {
		t.Fatalf("%+v %v current=%s", got, err, f.current)
	}

	// 预览后集群被别人改动，审批必须失效。
	next, err := e.PrepareRelease(project, "staging", "发布", "", kubeNew)
	if err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.current = kubeOther
	f.mu.Unlock()
	if e.ApproveRelease(next.ID) == nil || f.current != kubeOther {
		t.Fatal("stale approval applied")
	}
}

func TestKubeManifestReleaseAndRollback(t *testing.T) {
	f, kubeconfig := newFakeKube(t)
	project := kubeProject(t, kubeOld)
	e := engine(t)
	p := Platform{Kubeconfig: kubeconfig, Environments: []Environment{{
		Name: "staging", Service: "checkout", Namespace: kubeNS, WorkloadKind: "Deployment",
		Workload: kubeName, Container: kubeCont, Manifests: []string{kubeManifestFile},
		WindowMinutes: 5, MinRequests: 1, MaxLatency: 1,
	}}}
	if err := e.SavePlatform(project, p); err != nil {
		t.Fatal(err)
	}
	first, err := e.PrepareRelease(project, "staging", "发布", "", kubeNew)
	if err != nil {
		t.Fatal(err)
	}
	if first.Mode != "清单" || first.ManifestCommit == "" || f.dryRuns == 0 {
		t.Fatalf("%+v dry=%d", first, f.dryRuns)
	}
	if err := e.ApproveRelease(first.ID); err != nil {
		t.Fatal(err)
	}
	got, err := e.VerifyRelease(first.ID)
	if err != nil || got.State != "已验证" || f.current != kubeNew {
		t.Fatalf("%+v %v current=%s", got, err, f.current)
	}

	second, err := e.PrepareRelease(project, "staging", "发布", "", kubeOther)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.ApproveRelease(second.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.VerifyRelease(second.ID); err != nil {
		t.Fatal(err)
	}
	back, err := e.PrepareRelease(project, "staging", "回退", "", kubeNew)
	if err != nil {
		t.Fatal(err)
	}
	if back.Mode != "清单" || back.ManifestCommit != first.ManifestCommit {
		t.Fatalf("%+v", back)
	}
	if err := e.ApproveRelease(back.ID); err != nil {
		t.Fatal(err)
	}
	got, err = e.VerifyRelease(back.ID)
	if err != nil || got.State != "已验证" || f.current != kubeNew {
		t.Fatalf("%+v %v current=%s", got, err, f.current)
	}

	// 预览后清单被改动，审批必须失效。
	third, err := e.PrepareRelease(project, "staging", "发布", "", kubeOther)
	if err != nil {
		t.Fatal(err)
	}
	editKubeProject(t, project, kubeOther)
	if e.ApproveRelease(third.ID) == nil {
		t.Fatal("changed manifest approved")
	}
}

func kubeProject(t *testing.T, image string) string {
	t.Helper()
	dir := t.TempDir()
	writeKubeManifest(t, dir, image)
	ctx := context.Background()
	cmd := func(args ...string) {
		t.Helper()
		if _, err := git(ctx, dir, nil, args...); err != nil {
			t.Fatal(err)
		}
	}
	cmd("init", "-q")
	cmd("add", kubeManifestFile)
	cmd("-c", "user.name=Test", "-c", "user.email=test@localhost", "commit", "-qm", "base")
	return dir
}

func writeKubeManifest(t *testing.T, dir, image string) {
	t.Helper()
	body := fmt.Sprintf(`apiVersion: apps/v1
kind: Deployment
metadata:
  name: checkout
  namespace: shop
spec:
  replicas: 1
  selector:
    matchLabels:
      app: checkout
  template:
    metadata:
      labels:
        app: checkout
    spec:
      containers:
      - name: checkout
        image: %s
`, image)
	if err := os.WriteFile(filepath.Join(dir, kubeManifestFile), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

func editKubeProject(t *testing.T, dir, image string) {
	t.Helper()
	writeKubeManifest(t, dir, image)
	if _, err := git(context.Background(), dir, nil, "add", kubeManifestFile); err != nil {
		t.Fatal(err)
	}
	if _, err := git(context.Background(), dir, nil, "-c", "user.name=Test", "-c", "user.email=test@localhost", "commit", "-qm", "change"); err != nil {
		t.Fatal(err)
	}
}

func TestKubeConnectionAndContexts(t *testing.T) {
	f, kubeconfig := newFakeKube(t)
	project := t.TempDir()
	e := engine(t)
	p := Platform{Kubeconfig: kubeconfig, KubeContext: "test", Environments: []Environment{{
		Name: "staging", Service: "checkout", Namespace: kubeNS, WorkloadKind: "Deployment",
		Workload: kubeName, Container: kubeCont, WindowMinutes: 5, MinRequests: 1, MaxLatency: 1,
	}}}
	if err := e.SavePlatform(project, p); err != nil {
		t.Fatal(err)
	}
	info, err := e.TestKube(project)
	if err != nil {
		t.Fatal(err)
	}
	if info.Context != "test" || info.Version != "v1.35.0" || !strings.Contains(info.Cluster, f.server.URL) || len(info.Namespaces) != 1 {
		t.Fatalf("%+v", info)
	}
	contexts, err := KubeContexts(kubeconfig)
	if err != nil || len(contexts) != 1 || contexts[0] != "test" {
		t.Fatalf("%v %v", contexts, err)
	}
}

func TestKubePerEnvironmentClusters(t *testing.T) {
	fA, kcA := newFakeKube(t)
	fB, kcB := newFakeKube(t)
	project := t.TempDir()
	e := engine(t)
	p := Platform{Kubeconfig: kcA, Environments: []Environment{
		{Name: "staging", Service: "checkout", Namespace: kubeNS, WorkloadKind: "Deployment", Workload: kubeName, Container: kubeCont, WindowMinutes: 5},
		{Name: "prod", Service: "checkout", Namespace: kubeNS, WorkloadKind: "Deployment", Workload: kubeName, Container: kubeCont, Kubeconfig: kcB, WindowMinutes: 5},
	}}
	if err := e.SavePlatform(project, p); err != nil {
		t.Fatal(err)
	}
	a, err := e.TestKubeEnv(project, "staging")
	if err != nil || !strings.Contains(a.Cluster, fA.server.URL) {
		t.Fatalf("%+v %v", a, err)
	}
	b, err := e.TestKubeEnv(project, "prod")
	if err != nil || !strings.Contains(b.Cluster, fB.server.URL) {
		t.Fatalf("%+v %v", b, err)
	}
	r, err := e.PrepareRelease(project, "prod", "发布", "", kubeNew)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(r.Cluster, fB.server.URL) || r.KubeContext != "test" {
		t.Fatalf("%+v", r)
	}
	if err := e.ApproveRelease(r.ID); err != nil {
		t.Fatal(err)
	}
	got, err := e.VerifyRelease(r.ID)
	if err != nil || got.State != "已验证" {
		t.Fatalf("%+v %v", got, err)
	}
	if fB.current != kubeNew || fA.current != kubeOld {
		t.Fatalf("prod=%s staging=%s", fB.current, fA.current)
	}
}

func TestKubeManifestOnlyDeployAndRollback(t *testing.T) {
	f, kubeconfig := newFakeKube(t)
	dir := kubeProject(t, kubeNew)
	e := engine(t)
	p := Platform{Kubeconfig: kubeconfig, Environments: []Environment{{
		Name: "staging", Service: "checkout", Manifests: []string{kubeManifestFile}, WindowMinutes: 5,
	}}}
	if err := e.SavePlatform(dir, p); err != nil {
		t.Fatal(err)
	}
	first, err := e.PrepareRelease(dir, "staging", "发布", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if first.Mode != "清单" || first.Image != kubeNew || first.ManifestCommit == "" {
		t.Fatalf("%+v", first)
	}
	if err := e.ApproveRelease(first.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.VerifyRelease(first.ID); err != nil {
		t.Fatal(err)
	}
	if f.current != kubeNew {
		t.Fatalf("current=%s", f.current)
	}

	editKubeProject(t, dir, kubeOther)
	second, err := e.PrepareRelease(dir, "staging", "发布", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.ApproveRelease(second.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.VerifyRelease(second.ID); err != nil {
		t.Fatal(err)
	}
	if f.current != kubeOther {
		t.Fatalf("current=%s", f.current)
	}

	back, err := e.PrepareRelease(dir, "staging", "回退", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if back.Image != kubeNew || back.ManifestCommit != first.ManifestCommit {
		t.Fatalf("%+v", back)
	}
	if err := e.ApproveRelease(back.ID); err != nil {
		t.Fatal(err)
	}
	got, err := e.VerifyRelease(back.ID)
	if err != nil || got.State != "已验证" {
		t.Fatalf("%+v %v", got, err)
	}
	if f.current != kubeNew {
		t.Fatalf("current=%s", f.current)
	}
}
