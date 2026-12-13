package agent

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestApprovalPinsKubeTarget(t *testing.T) {
	a, pa := newFakeKube(t)
	b, pb := newFakeKube(t)
	e := engine(t)
	project := t.TempDir()
	if err := e.SavePlatform(project, Platform{Kubeconfig: pa, Environments: []Environment{{Name: "staging", Service: "checkout", Namespace: kubeNS, WorkloadKind: "Deployment", Workload: kubeName, Container: kubeCont, WindowMinutes: 5}}}); err != nil {
		t.Fatal(err)
	}
	r, err := e.PrepareRelease(project, "staging", "发布", "", kubeNew)
	if err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(pa)
	if err != nil {
		t.Fatal(err)
	}
	other, err := os.ReadFile(pb)
	if err != nil {
		t.Fatal(err)
	}
	switchTo := func(data []byte) {
		t.Helper()
		if err := os.WriteFile(pa, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, data := range [][]byte{other, bytes.ReplaceAll(original, []byte("namespace: "+kubeNS), []byte("namespace: changed")), bytes.ReplaceAll(original, []byte("test"), []byte("renamed"))} {
		switchTo(data)
		if err = e.ApproveRelease(r.ID); err == nil || a.current != kubeOld || b.current != kubeOld {
			t.Fatal("approved a changed target")
		}
	}
	switchTo(original)
	if err = e.ApproveRelease(r.ID); err != nil {
		t.Fatal(err)
	}
	switchTo(other)
	got, err := e.VerifyRelease(r.ID)
	if err != nil || got.State != "待人工确认" {
		t.Fatal(got.State, err)
	}
	switchTo(original)
	got, err = e.VerifyRelease(r.ID)
	if err != nil || got.State != "已验证" {
		t.Fatal(got.State, err)
	}
	switchTo(other)
	b.current = kubeNew
	if _, err = e.PrepareRelease(project, "staging", "回退", "", kubeOld); err == nil {
		t.Fatal("accepted rollback on another cluster")
	}
}

func TestSnapshotMigrationAndIsolation(t *testing.T) {
	dir := t.TempDir()
	e, err := Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	files := []manifestFile{{Name: "config.yaml", Data: []byte("stringData: private-value")}}
	legacy := map[string]any{"ID": "old", "Project": "p", "ManifestSnapshot": files, "State": "已验证"}
	if err = put(e.db, "release", "old", legacy); err != nil {
		t.Fatal(err)
	}
	e.Close()
	e, err = Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	var data, body []byte
	if err = e.db.QueryRow("SELECT data,body FROM objects JOIN release_snapshots USING(id) WHERE kind='release' AND id='old'").Scan(&data, &body); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(files)
	if bytes.Contains(data, []byte("ManifestSnapshot")) || bytes.Contains(body, raw) {
		t.Fatal("unencrypted snapshot")
	}
	rows, err := e.Releases("p")
	if err != nil || len(rows) != 1 || len(rows[0].ManifestSnapshot) != 0 {
		t.Fatal("snapshot exposed in history", err)
	}
	r := rows[0]
	if err = e.loadSnapshot(&r); err != nil || len(r.ManifestSnapshot) != 1 || !bytes.Equal(r.ManifestSnapshot[0].Data, files[0].Data) {
		t.Fatal("migration failed", err)
	}
	encoded, _ := json.Marshal(r)
	if bytes.Contains(encoded, []byte("ManifestSnapshot")) {
		t.Fatal("snapshot exposed to frontend")
	}
	body[len(body)-1] ^= 1
	if _, err = e.db.Exec("UPDATE release_snapshots SET body=? WHERE id='old'", body); err != nil {
		t.Fatal(err)
	}
	if e.loadSnapshot(&r) == nil {
		t.Fatal("accepted corrupted snapshot")
	}
}

func TestSnapshotRetention(t *testing.T) {
	e := engine(t)
	for _, id := range []string{"1", "2", "3", "4", "5"} {
		state := "已验证"
		if id == "4" {
			state = "执行中"
		}
		if id == "5" {
			state = "待授权"
		}
		if err := e.storePreview(Release{ID: id, State: state, Expires: "2020-01-01T00:00:00Z", ManifestSnapshot: []manifestFile{{Name: "test"}}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.pruneSnapshots(time.Now()); err != nil {
		t.Fatal(err)
	}
	var kept string
	if err := e.db.QueryRow("SELECT group_concat(id,'') FROM (SELECT id FROM release_snapshots ORDER BY id)").Scan(&kept); err != nil || kept != "234" {
		t.Fatal(kept, err)
	}
}

func TestManifestRejectsSymlink(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(".env", filepath.Join(dir, "app.yaml")); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if _, err = readManifestFile(root, "app.yaml"); err == nil {
		t.Fatal("accepted manifest symlink")
	}
}
