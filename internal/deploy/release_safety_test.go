package deploy

import (
	"os"
	"path/filepath"
	"testing"
)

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
