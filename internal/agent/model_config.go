package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Model 是可以在设置里维护的模型配置（端点、模型名、凭据）。
type Model struct {
	ID, Name, Endpoint, Model, KeyRef string
	HasAPIKey                         bool
}

type storedModel struct {
	ID, Name, Endpoint, Model, KeyRef string
	APIKey                            string `json:"apiKey,omitempty"`
}

type modelsFile struct {
	Active   string        `json:"active,omitempty"`
	MaxSteps int           `json:"maxSteps,omitempty"`
	Models   []storedModel `json:"models"`
}

func (e *Engine) modelsPath() string { return filepath.Join(e.Dir, "config", "models.json") }

// 旧版单模型配置文件，只在迁移时读取。
func (e *Engine) legacyModelPath() string { return filepath.Join(e.Dir, "config", "model.json") }

func defaultSettings() Settings {
	return Settings{Endpoint: "http://localhost:11434/v1", MaxSteps: 24, Minutes: 30, RetentionDays: 30}
}

func modelView(m storedModel) Model {
	return Model{ID: m.ID, Name: m.Name, Endpoint: m.Endpoint, Model: m.Model, KeyRef: m.KeyRef, HasAPIKey: m.APIKey != "" || m.KeyRef != ""}
}

func activeStored(f modelsFile) *storedModel {
	for i := range f.Models {
		if f.Models[i].ID == f.Active {
			return &f.Models[i]
		}
	}
	if len(f.Models) > 0 {
		return &f.Models[0]
	}
	return nil
}

func (e *Engine) readModels() (modelsFile, error) {
	b, err := os.ReadFile(e.modelsPath())
	if errors.Is(err, os.ErrNotExist) {
		return modelsFile{}, nil
	}
	if err != nil {
		return modelsFile{}, err
	}
	var f modelsFile
	if json.Unmarshal(b, &f) != nil {
		return f, errors.New("模型配置文件格式错误")
	}
	return f, nil
}

// Models 返回所有已保存的模型配置，不包含密钥。
func (e *Engine) Models() ([]Model, error) {
	f, err := e.readModels()
	if err != nil {
		return nil, err
	}
	out := []Model{}
	for _, m := range f.Models {
		out = append(out, modelView(m))
	}
	return out, nil
}

// Settings 返回当前选中模型和执行预算。
func (e *Engine) Settings() (Settings, error) {
	s := defaultSettings()
	f, err := e.readModels()
	if err != nil {
		return s, err
	}
	if m := activeStored(f); m != nil {
		s.ModelID, s.Endpoint, s.Model = m.ID, m.Endpoint, m.Model
		s.KeyRef, s.HasAPIKey = m.KeyRef, m.APIKey != "" || m.KeyRef != ""
	}
	if f.MaxSteps >= 4 && f.MaxSteps <= 200 {
		s.MaxSteps = f.MaxSteps
	}
	return s, nil
}

// SaveBudget 保存每个用户回合允许的工具调用上限。
func (e *Engine) SaveBudget(maxSteps int) error {
	if maxSteps < 4 || maxSteps > 200 {
		return errors.New("每轮工具调用上限需在 4 到 200 之间")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	f, err := e.readModels()
	if err != nil {
		return err
	}
	if f.Models == nil {
		f.Models = []storedModel{}
	}
	f.MaxSteps = maxSteps
	return writePrivateJSON(e.modelsPath(), f)
}

// SaveModel 新增或更新一个模型配置；密钥留空时保留原值。
func (e *Engine) SaveModel(m Model, input string, clear bool) (Model, error) {
	endpoint := strings.TrimSpace(m.Endpoint)
	modelName := strings.TrimSpace(m.Model)
	name := strings.TrimSpace(m.Name)
	if err := validateEndpoint(endpoint); err != nil {
		return Model{}, err
	}
	if modelName == "" {
		return Model{}, errors.New("请填写模型名称")
	}
	if name == "" {
		name = modelName
	}
	input = strings.TrimSpace(input)
	if strings.ContainsAny(input, "\r\n") || len(input) > 16384 {
		return Model{}, errors.New("API Key 格式无效")
	}
	if clear && input != "" {
		return Model{}, errors.New("请在替换和清除 API Key 中选择一项")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	f, err := e.readModels()
	if err != nil {
		return Model{}, err
	}
	index := -1
	for i := range f.Models {
		if f.Models[i].ID == m.ID && m.ID != "" {
			index = i
			break
		}
	}
	if m.ID != "" && index < 0 {
		return Model{}, errors.New("模型配置不存在")
	}
	next := storedModel{ID: m.ID, Name: name, Endpoint: endpoint, Model: modelName}
	if index >= 0 {
		next = f.Models[index]
		next.Name, next.Endpoint, next.Model = name, endpoint, modelName
		switch {
		case clear:
			next.APIKey, next.KeyRef = "", ""
		case input != "":
			next.APIKey, next.KeyRef = input, ""
		case (next.APIKey != "" || next.KeyRef != "") && strings.TrimRight(endpoint, "/") != strings.TrimRight(f.Models[index].Endpoint, "/"):
			return Model{}, errors.New("更换模型地址时，请重新输入 API Key，或选择清除原密钥")
		}
	} else {
		next.ID = id()
		if clear {
			next.APIKey, next.KeyRef = "", ""
		}
		if input != "" {
			next.APIKey, next.KeyRef = input, ""
		}
		f.Models = append(f.Models, next)
		index = len(f.Models) - 1
	}
	if f.Active == "" {
		f.Active = next.ID
	}
	f.Models[index] = next
	if err := writePrivateJSON(e.modelsPath(), f); err != nil {
		return Model{}, err
	}
	return modelView(next), nil
}

// ActivateModel 切换当前使用的模型。
func (e *Engine) ActivateModel(modelID string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	f, err := e.readModels()
	if err != nil {
		return err
	}
	for _, m := range f.Models {
		if m.ID == modelID {
			f.Active = modelID
			return writePrivateJSON(e.modelsPath(), f)
		}
	}
	return errors.New("模型配置不存在")
}

// RemoveModel 删除模型配置；删除当前模型时自动切到第一个可用模型。
func (e *Engine) RemoveModel(modelID string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	f, err := e.readModels()
	if err != nil {
		return err
	}
	kept := f.Models[:0]
	for _, m := range f.Models {
		if m.ID != modelID {
			kept = append(kept, m)
		}
	}
	if len(kept) == len(f.Models) {
		return errors.New("模型配置不存在")
	}
	f.Models = kept
	if f.Active == modelID {
		f.Active = ""
		if len(f.Models) > 0 {
			f.Active = f.Models[0].ID
		}
	}
	return writePrivateJSON(e.modelsPath(), f)
}

// SaveModelSettings 兼容旧调用：更新当前模型，或创建第一个模型。
func (e *Engine) SaveModelSettings(s Settings, input string, clear bool) error {
	f, err := e.readModels()
	if err != nil {
		return err
	}
	m := Model{Endpoint: s.Endpoint, Model: s.Model}
	if active := activeStored(f); active != nil {
		m.ID, m.Name = active.ID, active.Name
	}
	_, err = e.SaveModel(m, input, clear)
	return err
}

// writePrivateJSON 以 0600 权限原子写入配置文件。
func writePrivateJSON(dest string, v any) error {
	dir := filepath.Dir(dest)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".config-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	err = enc.Encode(v)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), dest)
}

// migrateModels 把旧版单模型配置或按项目保存的模型配置迁移成模型列表。
func (e *Engine) migrateModels() error {
	if _, err := os.Stat(e.modelsPath()); !errors.Is(err, os.ErrNotExist) {
		return nil
	}
	legacy := storedModel{}
	if b, err := os.ReadFile(e.legacyModelPath()); err == nil {
		var old struct {
			Endpoint, Model string
			KeyRef          string
			APIKey          string `json:"apiKey,omitempty"`
		}
		if json.Unmarshal(b, &old) == nil {
			legacy = storedModel{Endpoint: old.Endpoint, Model: old.Model, KeyRef: old.KeyRef, APIKey: old.APIKey}
		}
	}
	if legacy.Endpoint == "" {
		legacy = legacyFromProjects(e.Dir)
	}
	if legacy.Endpoint == "" {
		return nil
	}
	legacy.ID = id()
	if legacy.Name == "" {
		legacy.Name = legacy.Model
	}
	if legacy.Name == "" {
		legacy.Name = "默认模型"
	}
	return writePrivateJSON(e.modelsPath(), modelsFile{Active: legacy.ID, Models: []storedModel{legacy}})
}

func legacyFromProjects(dir string) storedModel {
	matches, err := filepath.Glob(filepath.Join(dir, "config", "projects", "*.json"))
	if err != nil || len(matches) == 0 {
		return storedModel{}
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
		return storedModel{}
	}
	b, err := os.ReadFile(newest)
	if err != nil {
		return storedModel{}
	}
	var legacy struct {
		Settings Settings `json:"settings"`
		APIKey   string   `json:"apiKey,omitempty"`
	}
	if json.Unmarshal(b, &legacy) != nil || legacy.Settings.Endpoint == "" {
		return storedModel{}
	}
	return storedModel{Name: legacy.Settings.Model, Endpoint: legacy.Settings.Endpoint, Model: legacy.Settings.Model, KeyRef: legacy.Settings.KeyRef, APIKey: legacy.APIKey}
}

// ModelKey 返回已保存的模型密钥，供用户在设置里查看或复制。
func (e *Engine) ModelKey(modelID string) (string, error) {
	f, err := e.readModels()
	if err != nil {
		return "", err
	}
	for _, m := range f.Models {
		if m.ID != modelID {
			continue
		}
		if m.APIKey != "" {
			return m.APIKey, nil
		}
		if m.KeyRef != "" {
			return key(context.Background(), m.KeyRef)
		}
		return "", nil
	}
	return "", errors.New("模型配置不存在")
}

// ModelList 从模型端点读取可用模型名称，供设置页选择。
// apiKey 为空时，若 modelID 对应已保存的配置则复用其密钥。
func (e *Engine) ModelList(endpoint, modelID, apiKey string) ([]string, error) {
	endpoint = strings.TrimSpace(endpoint)
	if err := validateEndpoint(endpoint); err != nil {
		return nil, err
	}
	token := strings.TrimSpace(apiKey)
	if token == "" && modelID != "" {
		f, err := e.readModels()
		if err != nil {
			return nil, err
		}
		for _, m := range f.Models {
			if m.ID != modelID {
				continue
			}
			if m.APIKey != "" {
				token = m.APIKey
			} else {
				token, err = key(context.Background(), m.KeyRef)
				if err != nil {
					return nil, err
				}
			}
			break
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	url := strings.TrimRight(endpoint, "/") + "/models"
	var data struct{ Data []struct{ ID string } }
	if err := requestWithToken(ctx, "GET", url, token, nil, &data); err != nil {
		fmt.Fprintf(os.Stderr, "model list %s failed: %v\n", url, err)
		return nil, fmt.Errorf("获取模型列表失败: %w", err)
	}
	ids := []string{}
	for _, m := range data.Data {
		if id := strings.TrimSpace(m.ID); id != "" {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	fmt.Fprintf(os.Stderr, "model list %s: %d models\n", url, len(ids))
	return ids, nil
}

// modelToken 返回指定模型配置中的凭据。
func (e *Engine) modelToken(ctx context.Context, modelID, endpoint string) (string, error) {
	f, err := e.readModels()
	if err != nil {
		return "", err
	}
	var found *storedModel
	for i := range f.Models {
		if modelID != "" && f.Models[i].ID == modelID {
			found = &f.Models[i]
			break
		}
		if modelID == "" && f.Models[i].Endpoint == endpoint {
			found = &f.Models[i]
			break
		}
	}
	if found == nil {
		return "", errors.New("模型配置已删除，请重新选择")
	}
	if found.Endpoint != endpoint {
		return "", errors.New("模型连接已变更，请重试")
	}
	if found.APIKey != "" {
		return found.APIKey, nil
	}
	// Preserve existing installations until the user replaces or clears the legacy reference.
	return key(ctx, found.KeyRef)
}
