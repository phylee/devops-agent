package agent

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestManifestResourceFailuresCannotVerify(t *testing.T) {
	f, _ := newFakeKube(t)
	var mu sync.Mutex
	failApply, conflict := false, false
	var config map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPatch && r.URL.Query().Get("force") == "true" {
			t.Error("force apply must be opt-in")
		}
		if strings.Contains(r.URL.Path, "/configmaps/settings") {
			mu.Lock()
			defer mu.Unlock()
			if r.Method == http.MethodGet {
				if config == nil {
					http.Error(w, "not found", 404)
					return
				}
				writeJSON(w, 200, config)
				return
			}
			if conflict {
				writeJSON(w, 409, map[string]any{"kind": "Status", "apiVersion": "v1", "status": "Failure", "reason": "Conflict", "message": "field owned by gitops", "code": 409})
				return
			}
			if failApply && r.URL.Query().Get("dryRun") == "" {
				http.Error(w, "apply failed", 500)
				return
			}
			var obj map[string]any
			if err := json.NewDecoder(r.Body).Decode(&obj); err != nil {
				t.Error(err)
			}
			if r.URL.Query().Get("dryRun") == "" {
				config = obj
			}
			writeJSON(w, 200, obj)
			return
		}
		f.handle(w, r)
	}))
	defer server.Close()
	e := engine(t)
	project := t.TempDir()
	writeKubeManifest(t, project, kubeOld)
	path := filepath.Join(project, kubeManifestFile)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, []byte("---\napiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: settings\n  namespace: shop\ndata:\n  mode: desired\n")...)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	p := Platform{Environments: []Environment{{Name: "prod", Service: "checkout", WindowMinutes: 10, Manifests: []string{kubeManifestFile}, Kubeconfig: writeKubeconfig(t, server.URL)}}}
	if err := e.SavePlatform(project, p); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	conflict = true
	mu.Unlock()
	if _, err := e.PrepareRelease(project, "prod", "发布", "", ""); err == nil || !strings.Contains(err.Error(), "gitops") {
		t.Fatalf("conflict was hidden: %v", err)
	}
	mu.Lock()
	conflict = false
	mu.Unlock()
	r, err := e.PrepareRelease(project, "prod", "发布", "", "")
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	failApply = true
	mu.Unlock()
	if err := e.ApproveRelease(r.ID); err == nil {
		t.Fatal("apply should fail")
	}
	got, err := e.VerifyRelease(r.ID)
	if err != nil || got.State != "部分完成" {
		t.Fatalf("%+v %v", got, err)
	}
	if len(got.Resources) != 2 || got.Resources[0].State != "结果未知" || got.Resources[1].State != "待执行" {
		t.Fatalf("missing execution ledger: %+v", got.Resources)
	}
	// Workload is already healthy at the target image; it cannot hide a failed ConfigMap.
	mu.Lock()
	failApply = false
	mu.Unlock()
	r, err = e.PrepareRelease(project, "prod", "发布", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.ApproveRelease(r.ID); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	config["data"].(map[string]any)["mode"] = "drifted"
	mu.Unlock()
	got, err = e.VerifyRelease(r.ID)
	if err != nil || got.State != "待人工确认" || !strings.Contains(got.Problem, "ConfigMap") {
		t.Fatalf("drift ignored: %+v %v", got, err)
	}
	mu.Lock()
	config["data"].(map[string]any)["mode"] = "desired"
	mu.Unlock()
	got, err = e.VerifyRelease(r.ID)
	if err != nil || got.State != "已验证" {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestDesiredResourceComparison(t *testing.T) {
	desired := map[string]any{"spec": map[string]any{"containers": []any{map[string]any{"name": "app", "image": "v1"}}}}
	actual := map[string]any{"spec": map[string]any{"containers": []any{map[string]any{"name": "sidecar", "image": "extra"}, map[string]any{"name": "app", "image": "v1", "imagePullPolicy": "Always"}}}, "status": map[string]any{"ready": true}}
	if !containsDesired(actual, desired) {
		t.Fatal("server default fields and injected named items rejected")
	}
	actual["spec"].(map[string]any)["containers"].([]any)[1].(map[string]any)["image"] = "v2"
	if containsDesired(actual, desired) {
		t.Fatal("wrong requested image accepted")
	}
}

func TestSecretVerificationUsesStoredData(t *testing.T) {
	desired := map[string]any{"kind": "Secret", "stringData": map[string]any{"password": "example"}}
	actual := map[string]any{"kind": "Secret", "data": map[string]any{"password": "ZXhhbXBsZQ=="}}
	if !containsDesired(actual, manifestComparable(desired)) {
		t.Fatal("stringData incorrectly reported as drift")
	}
}
