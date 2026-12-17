package main

import (
	"devops-agent/internal/agent"
	"devops-agent/internal/skill"
)

func (a *App) Skills() ([]agent.Skill, error)               { return a.core.Skills() }
func (a *App) PreviewSkill(dir string) (agent.Skill, error) { return skill.PreviewSkill(dir) }
func (a *App) SaveSkill(s agent.Skill) (agent.Skill, error) { return a.core.SaveSkill(s) }
func (a *App) Bindings(p string) ([]agent.Binding, error)   { return a.core.Bindings(p) }
func (a *App) BindSkill(p, name, version string, on bool) error {
	return a.core.BindSkill(p, name, version, on)
}
func (a *App) UninstallSkill(name string) error { return a.core.UninstallSkill(name) }

func (a *App) SuggestSkill(p, goal string) (string, error) { return a.core.SuggestSkill(p, goal) }
