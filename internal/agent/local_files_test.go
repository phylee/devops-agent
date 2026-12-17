package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"devops-agent/internal/identity"
	"devops-agent/internal/workspace"
)

func TestRawVersionDetectsSecretChange(t *testing.T) {
	e := engine(t)
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if _, err := workspace.WriteLocal(root, "config.txt", "password=old\n"); err != nil {
		t.Fatal(err)
	}
	task := Task{ID: "raw-version", Request: Request{Project: dir}}
	out := e.applyAction(context.Background(), &task, root, agentAction{Read: "config.txt"}, map[string]bool{})
	if strings.Contains(out, "password=old") || !strings.Contains(out, "[REDACTED]") {
		t.Fatal("read must remain redacted")
	}
	if _, err := workspace.WriteLocal(root, "config.txt", "password=new\n"); err != nil {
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
	task.ReadVersions["config.txt"] = identity.Digest([]byte("merged"))
	out = e.applyAction(context.Background(), &task, root, agentAction{Delete: "config.txt"}, map[string]bool{})
	if !strings.Contains(out, "重新读取") {
		t.Fatal("accepted legacy version")
	}
}
