package model

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"devops-agent/internal/identity"
)

// migrateModels 把旧版单模型配置或按项目保存的模型配置迁移成模型列表。
func (e *Service) MigrateModels() error {
	if b, err := os.ReadFile(e.ModelsPath()); !errors.Is(err, os.ErrNotExist) {
		if err != nil {
			return err
		}
		var raw map[string]json.RawMessage
		if json.Unmarshal(b, &raw) != nil || raw["models"] == nil || raw["providers"] != nil {
			return nil
		}
		f, err := decodeModels(b)
		if err != nil {
			return err
		}
		return e.writeModels(f)
	}
	legacy := StoredModel{}
	if b, err := os.ReadFile(e.legacyModelPath()); err == nil {
		var old struct {
			Endpoint, Model string
			APIKey          string `json:"apiKey,omitempty"`
		}
		if json.Unmarshal(b, &old) == nil {
			legacy = StoredModel{Endpoint: old.Endpoint, Model: old.Model, APIKey: old.APIKey}
		}
	}
	if legacy.Endpoint == "" {
		legacy = legacyFromProjects(e.Dir)
	}
	if legacy.Endpoint == "" {
		return nil
	}
	legacy.ID = identity.NewID()
	if legacy.Name == "" {
		legacy.Name = legacy.Model
	}
	if legacy.Name == "" {
		legacy.Name = "默认模型"
	}
	return e.writeModels(ModelsFile{Active: legacy.ID, Models: []StoredModel{legacy}})
}

func legacyFromProjects(dir string) StoredModel {
	matches, err := filepath.Glob(filepath.Join(dir, "config", "projects", "*.json"))
	if err != nil || len(matches) == 0 {
		return StoredModel{}
	}
	newest, newestAt := "", time.Time{}
	for _, match := range matches {
		info, err := os.Stat(match)
		if err != nil {
			continue
		}
		if info.ModTime().After(newestAt) {
			newest, newestAt = match, info.ModTime()
		}
	}
	if newest == "" {
		return StoredModel{}
	}
	b, err := os.ReadFile(newest)
	if err != nil {
		return StoredModel{}
	}
	var legacy struct {
		Settings Settings `json:"settings"`
		APIKey   string   `json:"apiKey,omitempty"`
	}
	if json.Unmarshal(b, &legacy) != nil || legacy.Settings.Endpoint == "" {
		return StoredModel{}
	}
	return StoredModel{Name: legacy.Settings.Model, Endpoint: legacy.Settings.Endpoint, Model: legacy.Settings.Model, APIKey: legacy.APIKey}
}
