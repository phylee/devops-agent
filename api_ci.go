package main

import (
	"devops-agent/internal/agent"
	"devops-agent/internal/ci"
)

func (a *App) Platform(p string) (agent.Platform, error)          { return a.core.Platform(p) }
func (a *App) SuggestedPlatform(p string) (agent.Platform, error) { return agent.SuggestedPlatform(p) }
func (a *App) TestCI(in agent.CIDraft) (string, error)            { return ci.TestCI(in) }
func (a *App) SaveCI(p string, c agent.CIDraft) error             { return a.core.SaveCI(p, c) }

func (a *App) InspectCI(p, run string) (agent.CIReport, error) { return a.core.InspectCI(p, run) }

func (a *App) RetryCI(p, run, sha string) error { return a.core.RetryCI(p, run, sha) }

func (a *App) TriggerBuild(p, ref string, inputs map[string]string) (string, error) {
	return a.core.TriggerBuild(p, ref, inputs)
}
func (a *App) JenkinsQueue(project string, queueID int64, branch string, number int64) (agent.JenkinsQueueItem, error) {
	return a.core.JenkinsQueue(project, queueID, branch, number)
}
func (a *App) BuildRuns(p string) ([]agent.Run, error)           { return a.core.BuildRuns(p) }
func (a *App) BuildLogs(p, run string) ([]agent.BuildLog, error) { return a.core.BuildLogs(p, run) }
