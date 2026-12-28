package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRangeAndRegex(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte(strings.Repeat("abc\n", 40000)+"last"), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	got, _, err := ReadRange(root, "a.go", -1, 0)
	if err != nil || !strings.Contains(got, "40001 | last") {
		t.Fatal(got, err)
	}
	got, err = Search(t.Context(), dir, Query{Glob: "*.go", Regex: true, Query: "^LAST$", IgnoreCase: true})
	if err != nil || !strings.Contains(got, "a.go:40001:") {
		t.Fatal(got, err)
	}
}
