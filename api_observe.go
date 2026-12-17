package main

import (
	"devops-agent/internal/agent"
)

func (a *App) Observability(p string) (agent.ObservabilityView, error) {
	return a.core.Observability(p)
}
func (a *App) SaveObservability(p string, in agent.ObservabilityInput) error {
	return a.core.SaveObservationDraft(p, in)
}
func (a *App) DiscoverObservation(c agent.Connection) (agent.ObservationDiscovery, error) {
	return a.core.DiscoverObservation(c)
}
func (a *App) SuggestScope(question string) (agent.InvestigationScope, error) {
	return a.core.SuggestScope(question)
}
func (a *App) QuickInvestigate(p string, r agent.QuickRequest) (agent.Incident, error) {
	return a.core.QuickInvestigate(p, r)
}
func (a *App) AnalyzeIncident(p, id string) (agent.Incident, error) {
	return a.core.AnalyzeIncident(p, id)
}
func (a *App) TestConnection(p, id string) error { return a.core.TestConnection(p, id) }
func (a *App) TestConnectionConfig(c agent.Connection) error {
	return a.core.TestConnectionConfig(c)
}
func (a *App) Incidents(p string) ([]agent.Incident, error)   { return a.core.Incidents(p) }
func (a *App) IncidentByID(id string) (agent.Incident, error) { return a.core.IncidentByID(id) }

func (a *App) Investigate(p, env string) (agent.Incident, error) { return a.core.Investigate(p, env) }
