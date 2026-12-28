package agent

import (
	"context"
	rules "devops-agent/internal/coding/builtin"
	"devops-agent/internal/credential"
	"devops-agent/internal/textutil"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

type opsRequest struct {
	Action, Pipeline, Branch, Run, Environment, Incident string
	QueueID, Number                                      int64
}

// Only named project bindings are selectable. Never serialize Platform, PipelineDefinition or credentials.
func (e *Engine) devops(ctx context.Context, t *Task, a agentAction) (string, error) {
	var q opsRequest
	if err := json.Unmarshal(a.Args, &q); err != nil {
		return "", err
	}
	if !rules.Allowed(t.Mode, a.Op) || ctx.Err() != nil {
		return "", errors.New("操作已取消或模式不允许")
	}
	data, err := e.projectOperation(ctx, t, a.Op, q)
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(data)
	return textutil.CutText(credential.Redact(string(b)), 40000), err
}
func (e *Engine) projectOperation(ctx context.Context, t *Task, op string, q opsRequest) (any, error) {
	project := t.Project
	p, err := e.Platform(project)
	if err != nil {
		return nil, err
	}
	client := p.ciClient()
	if op == "trigger" {
		if strings.TrimSpace(q.Branch) == "" || strings.ContainsAny(q.Branch, "\r\n\x00") || len(q.Branch) > 256 {
			return nil, errors.New("请明确指定分支")
		}
		switch q.Action {
		case "build":
			detail := fmt.Sprintf("项目 %q\n%s %q %q\n分支 %q", project, client.Provider(), p.Repository+p.CI.Job, p.CI.Workflow, q.Branch)
			if !e.approve(ctx, t, "触发构建", detail) {
				return nil, errors.New("未授权触发构建")
			}
			return client.TriggerBuild(q.Branch, nil)
		case "pipeline":
			d, err := e.boundPipeline(project, q.Pipeline)
			if err != nil {
				return nil, err
			}
			detail := fmt.Sprintf("项目 %q\n流水线 %q (%s) · %q\n分支 %q\n使用已保存的参数，可能执行部署。", project, d.Name, d.Kind, d.ID, q.Branch)
			if !e.approve(ctx, t, "触发流水线", detail) {
				return nil, errors.New("未授权触发流水线")
			}
			return e.RunPipeline(project, d.ID, d.Revision, q.Branch, nil)
		}
		return nil, errors.New("仅支持 build 或 pipeline")
	}
	if op != "devops" {
		return nil, errors.New("未知操作")
	}
	switch q.Action {
	case "catalog":
		defs, err := e.Pipelines(project)
		if err != nil {
			return nil, err
		}
		var pipelines []map[string]string
		for _, d := range defs {
			pipelines = append(pipelines, map[string]string{"id": d.ID, "name": d.Name, "kind": d.Kind})
		}
		var envs []string
		for _, env := range p.Environments {
			envs = append(envs, env.Name)
		}
		return map[string]any{"pipelines": pipelines, "environments": envs, "ci": p.CI.Provider, "job": p.CI.Job, "workflow": p.CI.Workflow}, nil
	case "build_history":
		return client.BuildRuns()
	case "build_detail", "build_logs", "latest_failure":
		runs, err := client.BuildRuns()
		if err != nil {
			return nil, err
		}
		for _, run := range runs {
			if q.Action == "latest_failure" {
				if !strings.EqualFold(run.Conclusion, "failure") && !strings.EqualFold(run.Conclusion, "failed") {
					continue
				}
			} else if q.Run != run.URL && q.Run != fmt.Sprint(run.ID) {
				continue
			}
			if err = client.CheckBuildSource(BuildSource{URL: run.URL}); err != nil {
				return nil, err
			}
			if q.Action == "build_detail" {
				return client.InspectCI(ctx, run.URL)
			}
			if !e.approve(ctx, t, "读取构建日志并发送给当前模型", run.URL) {
				return nil, errors.New("未授权读取日志")
			}
			logs, err := client.BuildLogs(run.URL)
			return map[string]any{"run": run, "logs": logs}, err
		}
		return nil, errors.New("最近构建中没有符合条件的记录")
	case "queue":
		if q.Pipeline == "" {
			return client.JenkinsQueue(q.QueueID, q.Branch, q.Number)
		}
		d, err := e.boundPipeline(project, q.Pipeline)
		if err != nil {
			return nil, err
		}
		return e.PipelineQueue(project, d.ID, d.Revision, q.QueueID, q.Branch, q.Number)
	case "pipeline_history":
		d, err := e.boundPipeline(project, q.Pipeline)
		if err != nil {
			return nil, err
		}
		return e.PipelineRuns(project, d.ID, d.Revision)
	case "releases":
		return e.ReleaseSummaries(project)
	case "incidents":
		items, err := e.Incidents(project)
		if err != nil {
			return nil, err
		}
		list := []map[string]string{}
		for _, item := range items[:min(len(items), 15)] {
			list = append(list, map[string]string{"id": item.ID, "environment": item.Environment, "started": item.Started, "verdict": item.Verdict})
		}
		return list, nil
	case "incident":
		v, err := e.IncidentByID(q.Incident)
		if err != nil || v.Project != project {
			return nil, errors.New("未找到项目排查记录")
		}
		if !e.approve(ctx, t, "发送排查证据给当前模型", v.Environment+" · "+v.Started) {
			return nil, errors.New("未授权")
		}
		return v, nil
	case "investigate", "kube_status":
		env, err := p.environment(q.Environment)
		if err != nil {
			return nil, err
		}
		if !e.approve(ctx, t, "查询已配置环境并发送证据给当前模型", q.Action+" · "+env.Name) {
			return nil, errors.New("未授权")
		}
		if q.Action == "investigate" {
			return e.investigate(ctx, project, q.Environment)
		}
		k, err := p.clusterConfig().KubeClientFor(env)
		if err != nil {
			return nil, err
		}
		return k.Workload(ctx, env)
	}
	return nil, errors.New("未知项目查询")
}
func (e *Engine) boundPipeline(project, id string) (PipelineDefinition, error) {
	defs, err := e.Pipelines(project)
	if err != nil {
		return PipelineDefinition{}, err
	}
	for _, d := range defs {
		if d.ID == id && id != "" {
			return d, nil
		}
	}
	return PipelineDefinition{}, errors.New("流水线不属于当前项目")
}
