package agent

import (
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
