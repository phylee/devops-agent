package agent

import (
	"devops-agent/internal/ci"
	"devops-agent/internal/deploy"
)

func (p Platform) ciClient() ci.Client {
	return ci.Client{Repository: p.Repository, GitHubToken: p.GitHubToken, CI: p.CI}
}

func (e *Engine) loadCI(project string) (ci.Client, error) {
	p, err := e.Platform(project)
	return p.ciClient(), err
}

func (p *Platform) normalizeCI() error {
	c := p.ciClient()
	if err := c.NormalizeCI(); err != nil {
		return err
	}
	p.Repository, p.GitHubToken, p.CI = c.Repository, c.GitHubToken, c.CI
	return nil
}

func (p Platform) clusterConfig() deploy.Config {
	return deploy.Config{Kubeconfig: p.Kubeconfig, KubeContext: p.KubeContext}
}

func (e *Engine) BuildLogs(project, input string) ([]BuildLog, error) {
	c, err := e.loadCI(project)
	if err != nil {
		return nil, err
	}
	return c.BuildLogs(input)
}
