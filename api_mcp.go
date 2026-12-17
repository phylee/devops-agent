package main

import (
	"context"
	"time"

	"devops-agent/internal/agent"
)

func (a *App) Servers() ([]agent.ServerView, error)            { return a.core.Servers() }
func (a *App) SaveServer(s agent.Server) (agent.Server, error) { return a.core.SaveServer(s) }
func (a *App) RemoveServer(id string) error                    { return a.core.RemoveServer(id) }
func (a *App) Connect(id string) error                         { return a.core.Connect(id) }
func (a *App) Disconnect(id string)                            { a.core.Disconnect(id) }
func (a *App) Allow(p, s, t string, on bool) error             { return a.core.Allow(p, s, t, on) }
func (a *App) Grants(p string) ([]agent.Grant, error)          { return a.core.Grants(p) }
func (a *App) CallTool(task, server, name string, args map[string]any) (string, error) {
	ctx, c := context.WithTimeout(a.ctx, 30*time.Second)
	defer c()
	return a.core.CallTask(ctx, task, server, name, args)
}
