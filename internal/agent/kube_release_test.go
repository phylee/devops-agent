package agent

import (
	"testing"
	"time"

	"devops-agent/internal/deploy"
	"devops-agent/internal/identity"
)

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
	if r.Mode != "镜像" || r.Digest != deploy.ImageDigest(kubeNew) || r.PreviousImage != kubeOld || r.Namespace != kubeNS {
		t.Fatalf("%+v", r)
	}
	expired := r
	expired.ID = identity.NewID()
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
