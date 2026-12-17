package agent

import (
	"os"
	"path/filepath"
	"testing"
)

func TestModelConfigMigratesLegacyProjectFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "config", "projects"), 0700); err != nil {
		t.Fatal(err)
	}
	legacy := `{"settings":{"Endpoint":"https://legacy.example/v1","Model":"legacy","Remote":true,"MaxSteps":4},"apiKey":"legacy-key"}`
	if err := os.WriteFile(filepath.Join(dir, "config", "projects", "legacy.json"), []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	e, err := Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	s, err := e.Settings()
	if err != nil || s.Endpoint != "https://legacy.example/v1" || s.Model != "legacy" || !s.HasAPIKey {
		t.Fatal("legacy model config not migrated", s, err)
	}
	info, err := os.Stat(filepath.Join(dir, "config", "models.json"))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("migrated config permission: %v %v", info, err)
	}
}

func TestModelConfigMigratesSingleModelFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "config"), 0700); err != nil {
		t.Fatal(err)
	}
	legacy := `{"Endpoint":"https://single.example/v1","Model":"solo","Remote":true,"apiKey":"single-key"}`
	if err := os.WriteFile(filepath.Join(dir, "config", "model.json"), []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	e, err := Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	models, err := e.Models()
	if err != nil || len(models) != 1 || models[0].Endpoint != "https://single.example/v1" || !models[0].HasAPIKey {
		t.Fatal("single model not migrated", models, err)
	}
	s, err := e.Settings()
	if err != nil || s.ModelID != models[0].ID {
		t.Fatal("migrated model not active", s, err)
	}
}
