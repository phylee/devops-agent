package main

import (
	"errors"
	"strings"

	"devops-agent/internal/agent"
)

func (a *App) Settings() (agent.Settings, error) { return a.core.Settings() }
func (a *App) SaveBudget(maxSteps int) error     { return a.core.SaveBudget(maxSteps) }

func (a *App) Models() ([]agent.Model, error) { return a.core.Models() }
func (a *App) SaveModel(m agent.Model, apiKey string, clear bool) (agent.Model, error) {
	return a.core.SaveModel(m, apiKey, clear)
}
func (a *App) ModelKey(id string) (string, error) { return a.core.ModelKey(id) }
func (a *App) ModelList(endpoint, modelID, apiKey, protocol string, network agent.ProviderNetwork) ([]string, error) {
	return a.core.FetchProtocolModels(endpoint, modelID, apiKey, protocol, network)
}
func (a *App) ActivateModel(id string) error { return a.core.ActivateModel(id) }
func (a *App) RemoveModel(id string) error   { return a.core.RemoveModel(id) }

func (a *App) ImportModels(endpoint, source, key string, names []string, defaultName string) error {
	return a.core.ImportModels(endpoint, source, key, names)
}

func (a *App) ModelProviders() ([]agent.ModelProvider, error) { return a.core.ModelProviders() }
func (a *App) SaveProvider(source, endpoint, key string, names []string, defaultName, name, protocol string, network agent.ProviderNetwork) error {
	if strings.TrimSpace(name) == "" {
		return errors.New("请输入提供商名称")
	}
	return a.core.ConfigureProtocolProvider(source, endpoint, key, names, defaultName, name, protocol, network)
}
func (a *App) RemoveProvider(source string) error { return a.core.RemoveProvider(source) }
