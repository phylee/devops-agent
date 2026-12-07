package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalSymlinkBoundary(t *testing.T) {
	dir := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.Mkdir(filepath.Join(dir, ".ssh"), 0700))
	must(os.WriteFile(filepath.Join(dir, ".env"), []byte("PRIVATE_VALUE=keep"), 0600))
	must(os.WriteFile(filepath.Join(dir, ".ssh", "config"), []byte("private config"), 0600))
	must(os.Symlink(".env", filepath.Join(dir, "alias")))
	must(os.Symlink(".ssh", filepath.Join(dir, "aliasdir")))
	root, err := os.OpenRoot(dir)
	must(err)
	defer root.Close()
	for _, path := range []string{"alias", "aliasdir/config"} {
		t.Run(path, func(t *testing.T) {
			if _, err := readLocal(root, path); err == nil {
				t.Fatal("read followed symlink")
			}
			if _, err := localVersion(root, path); err == nil {
				t.Fatal("version followed symlink")
			}
			if _, err := writeLocal(root, path, "overwrite"); err == nil {
				t.Fatal("write followed symlink")
			}
			if _, err := editLocal(root, path, &localEdit{Find: "keep", Replace: "changed"}); err == nil {
				t.Fatal("edit followed symlink")
			}
			if err := deleteLocal(root, path); err == nil {
				t.Fatal("delete accepted symlink")
			}
		})
	}
	if _, err := writeLocal(root, "aliasdir/new/file", "bad"); err == nil {
		t.Fatal("created through symlink")
	}
	if _, err := listLocal(root, "aliasdir"); err == nil {
		t.Fatal("listed symlink directory")
	}
	if _, err := treeLocal(root, "aliasdir", 3); err == nil {
		t.Fatal("walked symlink directory")
	}
	b, err := os.ReadFile(filepath.Join(dir, ".env"))
	must(err)
	if string(b) != "PRIVATE_VALUE=keep" {
		t.Fatal("sensitive target changed")
	}
	b, err = os.ReadFile(filepath.Join(dir, ".ssh", "config"))
	must(err)
	if string(b) != "private config" {
		t.Fatal("sensitive directory target changed")
	}
}

func TestRawVersionDetectsSecretChange(t *testing.T) {
	e := engine(t)
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if _, err := writeLocal(root, "config.txt", "password=old\n"); err != nil {
		t.Fatal(err)
	}
	task := Task{ID: "raw-version", Request: Request{Project: dir}}
	out := e.applyAction(context.Background(), &task, root, agentAction{Read: "config.txt"}, map[string]bool{})
	if strings.Contains(out, "password=old") || !strings.Contains(out, "[REDACTED]") {
		t.Fatal("read must remain redacted")
	}
	if _, err := writeLocal(root, "config.txt", "password=new\n"); err != nil {
		t.Fatal(err)
	}
	out = e.applyAction(context.Background(), &task, root, agentAction{Write: &localWrite{Path: "config.txt", Content: "stale"}}, map[string]bool{})
	if !strings.Contains(out, "重新读取") {
		t.Fatal(out)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "config.txt"))
	if string(b) != "password=new\n" {
		t.Fatal("overwrote secret change")
	}
	e.applyAction(context.Background(), &task, root, agentAction{Read: "config.txt"}, map[string]bool{})
	out = e.applyAction(context.Background(), &task, root, agentAction{Write: &localWrite{Path: "config.txt", Content: "merged"}}, map[string]bool{})
	if !strings.Contains(out, "已写入") {
		t.Fatal(out)
	}
	// Old persisted redacted hashes must not authorize a mutation.
	task.ReadVersions["config.txt"] = digest([]byte("merged"))
	out = e.applyAction(context.Background(), &task, root, agentAction{Delete: "config.txt"}, map[string]bool{})
	if !strings.Contains(out, "重新读取") {
		t.Fatal("accepted legacy version")
	}
}

func TestAtomicLocalWriteFailureAndPermissions(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "script")
	if err := os.WriteFile(path, []byte("original"), 0750); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	parent, name, err := localParent(root, "script", false)
	if err != nil {
		t.Fatal(err)
	}
	defer parent.Close()
	injected := errors.New("injected disk write failure")
	_, err = atomicLocalWrite(parent, name, 0750, func(f *os.File) (int, error) { n, _ := f.WriteString("partial"); return n, injected })
	if !errors.Is(err, injected) {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	if string(b) != "original" {
		t.Fatal("failed write damaged original")
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatal("temporary file leaked")
	}
	// An open reader keeps the old inode, proving replacement rather than truncation.
	old, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	if _, err := writeLocal(root, "script", "replacement"); err != nil {
		t.Fatal(err)
	}
	b = make([]byte, 8)
	if _, err := old.Read(b); err != nil || string(b) != "original" {
		t.Fatal("old inode was overwritten")
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0750 {
		t.Fatalf("mode = %o", info.Mode().Perm())
	}
	if _, err := writeLocal(root, "nested/new/file", "created"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "directory"), 0700); err != nil {
		t.Fatal(err)
	}
	_, err = atomicLocalWrite(parent, "directory", 0600, func(f *os.File) (int, error) { return f.WriteString("data") })
	if err == nil {
		t.Fatal("rename over directory succeeded")
	}
	matches, _ := filepath.Glob(filepath.Join(dir, ".devops-agent-write-*"))
	if len(matches) > 0 {
		t.Fatal("rename failure leaked temporary file")
	}
}

func TestAtomicWritePinsParentDuringSymlinkSwap(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"public", ".ssh"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name, "config"), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	parent, name, err := localParent(root, "public/config", false)
	if err != nil {
		t.Fatal(err)
	}
	defer parent.Close()
	_, err = atomicLocalWrite(parent, name, 0600, func(f *os.File) (int, error) {
		if err := os.Rename(filepath.Join(dir, "public"), filepath.Join(dir, "moved")); err != nil {
			return 0, err
		}
		if err := os.Symlink(".ssh", filepath.Join(dir, "public")); err != nil {
			return 0, err
		}
		return f.WriteString("updated")
	})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, ".ssh", "config"))
	if string(b) != ".ssh" {
		t.Fatal("write followed swapped parent")
	}
	b, _ = os.ReadFile(filepath.Join(dir, "moved", "config"))
	if string(b) != "updated" {
		t.Fatal("write lost pinned parent")
	}
	if _, err := readLocal(root, "public/config"); err == nil {
		t.Fatal("subsequent read followed swapped parent")
	}
}
