package model

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"devops-agent/internal/httpclient"
	"devops-agent/internal/identity"
)

// Model 是可以在设置里维护的模型配置（端点、模型名、凭据）。
// API Key 明文保存在 config/models.json（0600），不再引用钥匙串。
type Model struct {
	ID, Name, Endpoint, Model string
	ProviderID, ProviderName  string
	HasAPIKey                 bool
}

type StoredModel struct {
	Network                   ProviderNetwork
	ID, Name, Endpoint, Model string
	ProviderID, ProviderName  string
	APIKey                    string `json:"apiKey,omitempty"`
}

type ModelsFile struct {
	Active   string        `json:"active,omitempty"`
	MaxSteps int           `json:"maxSteps,omitempty"`
	Models   []StoredModel `json:"models"`
}

func (e *Service) ModelsPath() string { return filepath.Join(e.Dir, "config", "models.json") }

// 旧版单模型配置文件，只在迁移时读取。
func (e *Service) legacyModelPath() string { return filepath.Join(e.Dir, "config", "model.json") }

func DefaultSettings() Settings {
	return Settings{Endpoint: "http://localhost:11434/v1", MaxSteps: 24, Minutes: 30, RetentionDays: 30}
}

func modelView(m StoredModel) Model {
	return Model{ProviderID: m.ProviderID, ProviderName: m.ProviderName, ID: m.ID, Name: m.Name, Endpoint: m.Endpoint, Model: m.Model, HasAPIKey: m.APIKey != ""}
}

func activeStored(f ModelsFile) *StoredModel {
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

func (e *Service) readModels() (ModelsFile, error) {
	b, err := os.ReadFile(e.ModelsPath())
	if errors.Is(err, os.ErrNotExist) {
		return ModelsFile{}, nil
	}
	if err != nil {
		return ModelsFile{}, err
	}
	return decodeModels(b)
}

// Models 返回所有已保存的模型配置，不包含密钥。
func (e *Service) Models() ([]Model, error) {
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
func (e *Service) Settings() (Settings, error) {
	return e.SettingsForModel("")
}
func (e *Service) SettingsForModel(modelID string) (Settings, error) {
	s := DefaultSettings()
	f, err := e.readModels()
	if err != nil {
		return s, err
	}
	m := activeStored(f)
	if modelID != "" {
		m = nil
		for i := range f.Models {
			if f.Models[i].ID == modelID {
				m = &f.Models[i]
				break
			}
		}
		if m == nil {
			return s, errors.New("所选模型已删除，请重新选择")
		}
	}
	if m != nil {
		s.ModelID, s.Endpoint, s.Model = m.ID, m.Endpoint, m.Model
		s.HasAPIKey = m.APIKey != ""
	}
	if f.MaxSteps >= 4 && f.MaxSteps <= 200 {
		s.MaxSteps = f.MaxSteps
	}
	return s, nil
}

// SaveBudget 保存每个用户回合允许的工具调用上限。
func (e *Service) SaveBudget(maxSteps int) error {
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
		f.Models = []StoredModel{}
	}
	f.MaxSteps = maxSteps
	return e.writeModels(f)
}

// SaveModel 新增或更新一个模型配置；密钥留空时保留原值。
func (e *Service) SaveModel(m Model, input string, clear bool) (Model, error) {
	endpoint := strings.TrimSpace(m.Endpoint)
	modelName := strings.TrimSpace(m.Model)
	name := strings.TrimSpace(m.Name)
	if err := httpclient.ValidateEndpoint(endpoint); err != nil {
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
	next := StoredModel{ID: m.ID, Name: name, Endpoint: endpoint, Model: modelName}
	if index >= 0 {
		next = f.Models[index]
		if next.provider().endpoint != strings.TrimRight(endpoint, "/") || clear || input != "" && input != next.APIKey {
			next.ProviderID, next.ProviderName = "", ""
		}
		next.Name, next.Endpoint, next.Model = name, endpoint, modelName
		switch {
		case clear:
			next.APIKey = ""
		case input != "":
			next.APIKey = input
		case next.APIKey != "" && strings.TrimRight(endpoint, "/") != strings.TrimRight(f.Models[index].Endpoint, "/"):
			return Model{}, errors.New("更换模型地址时，请重新输入 API Key，或选择清除原密钥")
		}
	} else {
		next.ID = identity.NewID()
		if clear {
			next.APIKey = ""
		}
		if input != "" {
			next.APIKey = input
		}
		f.Models = append(f.Models, next)
		index = len(f.Models) - 1
	}
	if f.Active == "" {
		f.Active = next.ID
	}
	f.Models[index] = next
	if err := e.writeModels(f); err != nil {
		return Model{}, err
	}
	return modelView(next), nil
}

// ActivateModel 切换当前使用的模型。
func (e *Service) ActivateModel(modelID string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	f, err := e.readModels()
	if err != nil {
		return err
	}
	for _, m := range f.Models {
		if m.ID == modelID {
			f.Active = modelID
			return e.writeModels(f)
		}
	}
	return errors.New("模型配置不存在")
}

// RemoveModel 删除模型配置；删除当前模型时自动切到第一个可用模型。
func (e *Service) RemoveModel(modelID string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	f, err := e.readModels()
	if err != nil {
		return err
	}
	kept := f.Models[:0]
	for _, m := range f.Models {
		if m.ID != modelID && m.ProviderID != modelID {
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
	return e.writeModels(f)
}

// SaveModelSettings 兼容旧调用：更新当前模型，或创建第一个模型。
func (e *Service) SaveModelSettings(s Settings, input string, clear bool) error {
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

// ModelKey 返回已保存的模型密钥，供用户在设置里查看或复制。
func (e *Service) ModelKey(modelID string) (string, error) {
	f, err := e.readModels()
	if err != nil {
		return "", err
	}
	for _, m := range f.Models {
		if m.ID != modelID && m.ProviderID != modelID {
			continue
		}
		return m.APIKey, nil
	}
	return "", errors.New("模型配置不存在")
}
