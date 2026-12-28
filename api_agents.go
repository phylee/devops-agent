package main

import "devops-agent/internal/agent"

func (a *App) AgentSettings() agent.AgentSettings                  { return a.core.AgentSettings() }
func (a *App) SaveAgent(rev string, v agent.AgentDefinition) error { return a.core.SaveAgent(rev, v) }
func (a *App) SetDefaultAgent(rev, id string) error                { return a.core.SetDefaultAgent(rev, id) }
func (a *App) DeleteAgent(rev, id string) error                    { return a.core.DeleteAgent(rev, id) }
func (a *App) TestAgent(v agent.AgentDefinition) (agent.AgentTest, error) {
	return a.core.TestAgent(a.ctx, v)
}
