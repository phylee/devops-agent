package main

import (
	"devops-agent/internal/agent"
	"devops-agent/internal/coding/acp"
	"devops-agent/internal/coding/codex"
)

func (a *App) Create(r agent.Request) (string, error)               { return a.core.Create(r) }
func (a *App) Tasks(p string) ([]agent.Task, error)                 { return a.core.Tasks(p) }
func (a *App) Task(k string) (agent.Task, error)                    { return a.core.Task(k) }
func (a *App) Send(k, text string) error                            { return a.core.Send(k, text) }
func (a *App) Events(id string, after int64) ([]agent.Event, error) { return a.core.Events(id, after) }
func (a *App) Resume(id string) error                               { return a.core.Resume(id) }
func (a *App) Cancel(id string)                                     { a.core.Cancel(id) }

func (a *App) TaskSummaries(p string, archived bool, offset int) (agent.TaskPage, error) {
	return a.core.TaskSummaries(p, archived, offset)
}
func (a *App) FileDiff(p, id string, turn int, path string) (agent.FileDiff, error) {
	return a.core.FileDiff(p, id, turn, path)
}
func (a *App) UndoFiles(p, id string, turn int, path string) error {
	return a.core.UndoFiles(p, id, turn, path)
}
func (a *App) ChatContext(p, id string, compact bool) (agent.HistoryContext, error) {
	return a.core.ChatContext(p, id, compact)
}
func (a *App) Regenerate(p, id, model string, count int) error {
	return a.core.Regenerate(p, id, model, count)
}
func (a *App) TaskMessages(p, id string, before int) (agent.Task, error) {
	return a.core.TaskMessages(p, id, before)
}
func (a *App) TaskView(p, id string) (agent.Task, error) { return a.core.TaskView(p, id) }
func (a *App) MessageSteps(p, id string, index int) ([]agent.Step, error) {
	return a.core.MessageSteps(p, id, index)
}
func (a *App) ArchiveTask(p, id string, archived bool) error {
	return a.core.ArchiveTask(p, id, archived)
}
func (a *App) DeleteTask(p, id string) error { return a.core.DeleteTask(p, id) }

func (a *App) SendWithModel(k, text, modelID string) error {
	return a.core.SendWithModel(k, text, modelID)
}
func (a *App) ResumeWithModel(k, modelID string) error { return a.core.ResumeWithModel(k, modelID) }

func (a *App) CodexInfo() codex.Info { return a.core.CodexInfo(a.ctx) }
func (a *App) DecideApproval(project, id, request string, allow bool) error {
	return a.core.DecideApproval(project, id, request, allow)
}
func (a *App) ACPAgents() agent.ACPList   { return a.core.ACPAgents() }
func (a *App) ACPInfo(id string) acp.Info { return a.core.ACPInfo(a.ctx, id) }
func (a *App) SendMode(id, text, model, mode string, files []string) error {
	return a.core.SendMode(id, text, model, mode, files)
}
func (a *App) Handoff(p, id string) (string, error)          { return a.core.Handoff(p, id) }
func (a *App) WorkspaceChanges(p string) ([]string, error)   { return a.core.WorkspaceChanges(p) }
func (a *App) WorkspacePatch(p, path string) (string, error) { return a.core.WorkspacePatch(p, path) }
