package main

import (
	"devops-agent/internal/agent"
	"devops-agent/internal/deploy"
)

func (a *App) SaveDeployment(p, revision, old string, env agent.Environment) error {
	return a.core.SaveDeployment(p, revision, old, env)
}

func (a *App) PrepareRelease(p, env, kind, run, digest string) (agent.Release, error) {
	return a.core.PrepareRelease(p, env, kind, run, digest)
}
func (a *App) ApproveRelease(id string) error                    { return a.core.ApproveRelease(id) }
func (a *App) VerifyRelease(id string) (agent.Release, error)    { return a.core.VerifyRelease(id) }
func (a *App) Releases(p string) ([]agent.ReleaseSummary, error) { return a.core.ReleaseSummaries(p) }
func (a *App) TestKube(p string) (agent.KubeInfo, error)         { return a.core.TestKube(p) }
func (a *App) TestKubeEnv(p, env string) (agent.KubeInfo, error) { return a.core.TestKubeEnv(p, env) }
func (a *App) TestKubeConfig(cfg, ctx string) (agent.KubeInfo, error) {
	return a.core.TestKubeConfig(cfg, ctx)
}
func (a *App) KubeContexts(path string) ([]string, error) { return deploy.KubeContexts(path) }
