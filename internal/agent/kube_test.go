package agent

import (
	"strings"
	"testing"

	"devops-agent/internal/deploy"
)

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
	contexts, err := deploy.KubeContexts(kubeconfig)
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
