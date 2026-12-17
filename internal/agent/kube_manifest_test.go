package agent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"devops-agent/internal/workspace"
)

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
		if _, err := workspace.Git(ctx, dir, nil, args...); err != nil {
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
	if _, err := workspace.Git(context.Background(), dir, nil, "add", kubeManifestFile); err != nil {
		t.Fatal(err)
	}
	if _, err := workspace.Git(context.Background(), dir, nil, "-c", "user.name=Test", "-c", "user.email=test@localhost", "commit", "-qm", "change"); err != nil {
		t.Fatal(err)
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
