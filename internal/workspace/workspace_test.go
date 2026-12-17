package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVisibleStatusHidesSensitivePaths(t *testing.T) {
	got := visibleStatus(" M answer\n?? .env\n?? .ssh/id_rsa\n?? docs/new.md\n")
	if strings.Contains(got, ".env") || strings.Contains(got, ".ssh") || !strings.Contains(got, "answer") || !strings.Contains(got, "docs/new.md") {
		t.Fatalf("unexpected status filter: %q", got)
	}
}

func TestListHidesSensitiveNames(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("SECRET=1"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, ".ssh"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ok.txt"), []byte("ok"), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	items, err := ListLocal(root, ".")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(items, "\n")
	if strings.Contains(joined, ".env") || strings.Contains(joined, ".ssh") || !strings.Contains(joined, "ok.txt") {
		t.Fatalf("sensitive names leaked: %v", items)
	}
}

func TestTreeLocalSkipsSensitiveAndHeavyDirs(t *testing.T) {
	dir := t.TempDir()
	for _, d := range []string{"docs", "node_modules/pkg", "build", "vendor/x"} {
		if err := os.MkdirAll(filepath.Join(dir, filepath.FromSlash(d)), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "docs", "guide.md"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("SECRET=1"), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	out, err := TreeLocal(root, ".", 3)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"docs/", "guide.md"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in %q", want, out)
		}
	}
	for _, bad := range []string{"node_modules", "build/", "vendor", ".env"} {
		if strings.Contains(out, bad) {
			t.Fatalf("leaked %q in %q", bad, out)
		}
	}
}
