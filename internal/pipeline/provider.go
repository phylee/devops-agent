package pipeline

import (
	"errors"
	"net/http"

	"devops-agent/internal/ci"
)

// Provider keeps each platform's history format intact at the desktop boundary.
type Provider interface {
	Test() (string, error)
	Trigger(branch string, inputs map[string]string) (string, error)
	History() (any, error)
}

type buildProvider struct{ ci.Client }

func (b buildProvider) Test() (string, error) {
	return ci.TestCI(ci.CIDraft{Repository: b.Repository, GitHubToken: b.GitHubToken, CI: b.CI})
}

func (b buildProvider) Trigger(branch string, inputs map[string]string) (string, error) {
	if branch == "" {
		return "", errors.New("请输入分支名")
	}
	return b.TriggerBuild(branch, inputs)
}

func (b buildProvider) History() (any, error) { return b.BuildRuns() }

func (c PipelineConfig) Test() (string, error) {
	if c.WebhookOnly {
		return "格式校验通过。未发送请求，无法验证触发权限。", nil
	}
	return TestPipeline(c)
}

func (c PipelineConfig) Trigger(branch string, inputs map[string]string) (string, error) {
	c.inputs = inputs
	_, err := c.request(http.MethodPost, branch)
	return "", err
}

func (c PipelineConfig) History() (any, error) { return c.history() }

func (d PipelineDefinition) provider(client ci.Client) Provider {
	if d.Kind == "http" {
		return d.HTTP
	}
	return buildProvider{client}
}
