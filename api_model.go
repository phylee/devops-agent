package main

import (
	"devops-agent/internal/agent"
)

func (a *App) Settings() (agent.Settings, error) { return a.core.Settings() }
func (a *App) SaveBudget(maxSteps int) error     { return a.core.SaveBudget(maxSteps) }

func (a *App) Models() ([]agent.Model, error) { return a.core.Models() }
func (a *App) SaveModel(m agent.Model, apiKey string, clear bool) (agent.Model, error) {
	return a.core.SaveModel(m, apiKey, clear)
}
func (a *App) ModelKey(id string) (string, error) { return a.core.ModelKey(id) }
func (a *App) ModelList(endpoint, modelID, apiKey string, network agent.ProviderNetwork) ([]string, error) {
	return a.core.FetchModels(endpoint, modelID, apiKey, network)
}
func (a *App) ActivateModel(id string) error { return a.core.ActivateModel(id) }
func (a *App) RemoveModel(id string) error   { return a.core.RemoveModel(id) }

func (a *App) ImportModels(endpoint, source, key string, names []string, defaultName string) error {
	return a.core.ImportModels(endpoint, source, key, names)
}

func (a *App) ModelProviders() ([]agent.ModelProvider, error) { return a.core.ModelProviders() }
func (a *App) SaveProvider(source, endpoint, key string, names []string, defaultName, name string, network agent.ProviderNetwork) error {
	return a.core.ConfigureProvider(source, endpoint, key, names, defaultName, name, network)
}
func (a *App) RemoveProvider(source string) error { return a.core.RemoveProvider(source) }
