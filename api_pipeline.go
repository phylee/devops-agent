package main

import (
	"devops-agent/internal/agent"
)

func (a *App) Pipelines(p string) ([]agent.PipelineDefinition, error) { return a.core.Pipelines(p) }
func (a *App) SaveDefinition(p string, d agent.PipelineDefinition) (string, error) {
	return a.core.SaveDefinition(p, d)
}
func (a *App) DeletePipeline(p, key, rev string) error { return a.core.DeletePipeline(p, key, rev) }
func (a *App) CheckPipeline(p string, d agent.PipelineDefinition) (string, error) {
	return a.core.CheckPipeline(p, d)
}
func (a *App) RunPipeline(p, key, rev, branch string, inputs map[string]string) (string, error) {
	return a.core.RunPipeline(p, key, rev, branch, inputs)
}
func (a *App) PipelineRuns(p, key, rev string) (any, error) { return a.core.PipelineRuns(p, key, rev) }
func (a *App) PipelineQueue(p, key, rev string, q int64, branch string, n int64) (agent.JenkinsQueueItem, error) {
	return a.core.PipelineQueue(p, key, rev, q, branch, n)
}
