package agent

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"devops-agent/internal/credential"
)

// Checks operate on a copy of the draft. Never dispatch or persist a job.
func TestCI(in CIDraft) (string, error) {
	p := Platform{Repository: strings.TrimSpace(in.Repository), GitHubToken: in.GitHubToken, CI: in.CI}
	if err := p.normalizeCI(); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if p.CI.Provider == "github" {
		if p.CI.Workflow == "" {
			return "", errors.New("请填写 GitHub 工作流文件名")
		}
		if err := credential.ValidSecret(p.GitHubToken); err != nil {
			return "", err
		}
		var workflow struct{ State string }
		if err := p.github(ctx, http.MethodGet, "/actions/workflows/"+url.PathEscape(p.CI.Workflow), nil, &workflow); err != nil {
			return "", err
		}
		if workflow.State != "active" {
			return "", errors.New("工作流未启用或状态不可用")
		}
		return "工作流可读且已启用。未测试触发权限。", nil
	}
	if err := credential.ValidSecret(p.CI.Token); err != nil {
		return "", err
	}
	c, err := p.jenkins()
	if err != nil {
		return "", err
	}
	var job struct {
		Buildable *bool
		Jobs      *[]struct{ Name string }
		Property  []struct{ ParameterDefinitions []struct{ Name string } }
	}
	tree := "buildable,property[parameterDefinitions[name]]"
	if p.CI.Multibranch {
		tree = "jobs[name]{0,1}"
	}
	if err = c.getJSON(ctx, c.jobURL(p.CI.Job)+"/api/json?tree="+url.QueryEscape(tree), &job); err != nil {
		return "", err
	}
	if p.CI.Multibranch {
		if job.Jobs == nil {
			return "", errors.New("未找到子作业列表，请检查多分支 Job 路径和权限")
		}
		if len(*job.Jobs) == 0 {
			return "", errors.New("未发现可见的分支作业，请检查分支索引和权限")
		}
		return "多分支 Job 可读，已发现子作业。未测试触发权限。", nil
	}
	if job.Buildable == nil || !*job.Buildable {
		return "", errors.New("Job 不可构建，请检查作业路径、类型或启用状态")
	}
	if p.CI.BranchParam == "" {
		return "", errors.New("Job 可读，请填写普通 Job 的分支参数名")
	}
	for _, prop := range job.Property {
		for _, param := range prop.ParameterDefinitions {
			if param.Name == p.CI.BranchParam {
				return "Job 可构建，已找到分支参数 " + param.Name + "。未测试触发权限。", nil
			}
		}
	}
	return "", fmt.Errorf("Job 可读，但未找到分支参数 %s，请检查参数名和读取权限", p.CI.BranchParam)
}

func TestPipeline(c PipelineConfig) (string, error) {
	c.trim()
	rows, err := c.history()
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("历史接口可读，解析到 %d 条记录。未调用触发接口。", len(rows)), nil
}
