package agent

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"

	"devops-agent/internal/credential"
	"devops-agent/internal/identity"
)

// A CI pipeline pins the destination but resolves credentials from the project at run time.
type PipelineDefinition struct {
	ID, Revision, Name, Kind, Source, Target, Ref, BranchParam string
	Multibranch                                                bool
	Inputs                                                     map[string]string
	HTTP                                                       PipelineConfig
}

type pipelineCatalog struct{ Items []PipelineDefinition }

func (e *Engine) Pipelines(project string) ([]PipelineDefinition, error) {
	b, err := os.ReadFile(e.pipelineFile(project))
	if errors.Is(err, os.ErrNotExist) {
		return []PipelineDefinition{}, nil
	}
	if err != nil {
		return nil, err
	}
	var file pipelineCatalog
	if err = json.Unmarshal(b, &file); err != nil {
		return nil, err
	}
	if file.Items != nil {
		return file.Items, nil
	}
	var old PipelineConfig
	if err = json.Unmarshal(b, &old); err != nil || old.TriggerURL == "" {
		return nil, errors.New("无法读取旧流水线配置")
	}
	return []PipelineDefinition{{ID: "legacy", Revision: "legacy", Name: "默认流水线", Kind: "http", HTTP: old}}, nil
}

var errPipelineChanged = errors.New("流水线已更新或删除，请刷新后重试")

func (e *Engine) pipeline(project, key, revision string) (PipelineDefinition, error) {
	items, err := e.Pipelines(project)
	if err != nil {
		return PipelineDefinition{}, err
	}
	for _, v := range items {
		if v.ID == key && v.Revision == revision {
			return v, nil
		}
	}
	return PipelineDefinition{}, errPipelineChanged
}

func (e *Engine) pipelinePlatform(project string, d PipelineDefinition) (Platform, error) {
	p, err := e.Platform(project)
	if err != nil {
		return p, err
	}
	if p.ciProvider() != d.Kind || d.Source == "" {
		return p, errors.New("请先在构建页配置对应的 CI 连接")
	}
	switch d.Kind {
	case "jenkins":
		if p.CI.URL != d.Source {
			return p, errors.New("Jenkins 地址已变更，请重新确认流水线连接")
		}
		p.CI.Job, p.CI.BranchParam, p.CI.Multibranch = d.Target, d.BranchParam, d.Multibranch
		if !d.Multibranch && d.BranchParam == "" {
			return p, errors.New("请填写分支参数名")
		}
	case "github":
		if p.Repository != d.Source {
			return p, errors.New("GitHub 仓库已变更，请重新确认流水线连接")
		}
		p.CI.Workflow = d.Target
	default:
		return p, errors.New("不支持的流水线类型")
	}
	if d.Target == "" {
		return p, errors.New("请填写 Job 或工作流文件名")
	}
	return p, p.normalizeCI()
}

func (e *Engine) preparePipeline(project string, d *PipelineDefinition) (Platform, error) {
	d.Name = strings.TrimSpace(d.Name)
	d.Target = strings.TrimSpace(d.Target)
	d.Ref = strings.TrimSpace(d.Ref)
	d.BranchParam = strings.TrimSpace(d.BranchParam)
	if d.Name == "" {
		return Platform{}, errors.New("请填写流水线名称")
	}
	if len(d.Inputs) > 50 {
		return Platform{}, errors.New("最多配置 50 个参数")
	}
	for k, v := range d.Inputs {
		if !labelValue.MatchString(k) || len(v) > 8192 || k == "branch" || d.Kind == "jenkins" && !d.Multibranch && k == d.BranchParam {
			return Platform{}, errors.New("参数名无效、与分支参数重复或默认值过长")
		}
	}
	if d.Kind == "http" {
		d.Source, d.Target, d.BranchParam, d.Multibranch = "", "", "", false
		d.HTTP.trim()
		if d.HTTP.WebhookOnly {
			d.HTTP.HistoryURL = ""
			d.HTTP.HistoryHeaders = ""
		}
		for k := range d.Inputs {
			if d.HTTP.Body != "" && !strings.Contains(d.HTTP.Body, "{{"+k+"}}") {
				return Platform{}, errors.New("请求体缺少参数占位符 {{" + k + "}}")
			}
		}
		return Platform{}, d.HTTP.validate()
	}
	d.HTTP = PipelineConfig{}
	return e.pipelinePlatform(project, *d)
}

func (e *Engine) SaveDefinition(project string, d PipelineDefinition) (string, error) {
	e.pipelineMu.Lock()
	defer e.pipelineMu.Unlock()
	if _, err := e.preparePipeline(project, &d); err != nil {
		return "", err
	}
	items, err := e.Pipelines(project)
	if err != nil {
		return "", err
	}
	index := -1
	for i, v := range items {
		if v.ID == d.ID && v.Revision == d.Revision {
			index = i
		}
		if v.ID != d.ID && strings.EqualFold(v.Name, d.Name) {
			return "", errors.New("该项目已存在同名流水线")
		}
	}
	if d.ID == "" {
		d.ID = identity.NewID()
		index = len(items)
		items = append(items, d)
	}
	if index < 0 {
		return "", errPipelineChanged
	}
	d.Revision = identity.NewID()
	items[index] = d
	return d.ID, credential.WritePrivateJSON(e.pipelineFile(project), pipelineCatalog{items})
}

func (e *Engine) DeletePipeline(project, key, revision string) error {
	e.pipelineMu.Lock()
	defer e.pipelineMu.Unlock()
	items, err := e.Pipelines(project)
	if err != nil {
		return err
	}
	for i, v := range items {
		if v.ID == key && v.Revision == revision {
			return credential.WritePrivateJSON(e.pipelineFile(project), pipelineCatalog{append(items[:i], items[i+1:]...)})
		}
	}
	return errPipelineChanged
}

func (e *Engine) CheckPipeline(project string, d PipelineDefinition) (string, error) {
	p, err := e.preparePipeline(project, &d)
	if err != nil {
		return "", err
	}
	if d.Kind == "http" {
		if d.HTTP.WebhookOnly {
			return "格式校验通过。未发送请求，无法验证触发权限。", nil
		}
		return TestPipeline(d.HTTP)
	}
	return TestCI(CIDraft{Repository: p.Repository, GitHubToken: p.GitHubToken, CI: p.CI})
}

func (e *Engine) RunPipeline(project, key, revision, branch string, values map[string]string) (string, error) {
	d, err := e.pipeline(project, key, revision)
	if err != nil {
		return "", err
	}
	p, err := e.preparePipeline(project, &d)
	if err != nil {
		return "", err
	}
	for k, v := range values {
		if _, ok := d.Inputs[k]; !ok || len(v) > 8192 {
			return "", errors.New("流水线参数未知或过长")
		}
		d.Inputs[k] = v
	}
	branch = strings.TrimSpace(branch)
	if d.Kind != "http" {
		if branch == "" {
			return "", errors.New("请输入分支名")
		}
		return p.triggerBuild(branch, d.Inputs)
	}
	d.HTTP.inputs = d.Inputs
	_, err = d.HTTP.request(http.MethodPost, branch)
	return "", err
}

func (e *Engine) PipelineRuns(project, key, revision string) (any, error) {
	d, err := e.pipeline(project, key, revision)
	if err != nil {
		return nil, err
	}
	if d.Kind == "http" {
		return d.HTTP.history()
	}
	p, err := e.pipelinePlatform(project, d)
	if err != nil {
		return nil, err
	}
	return p.buildRuns()
}

func (e *Engine) PipelineQueue(project, key, revision string, queueID int64, branch string, number int64) (JenkinsQueueItem, error) {
	d, err := e.pipeline(project, key, revision)
	if err != nil {
		return JenkinsQueueItem{}, err
	}
	p, err := e.pipelinePlatform(project, d)
	if err != nil {
		return JenkinsQueueItem{}, err
	}
	return p.jenkinsQueue(queueID, branch, number)
}
