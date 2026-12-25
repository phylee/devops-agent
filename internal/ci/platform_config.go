package ci

import (
	"errors"
	"strings"

	"devops-agent/internal/httpclient"
	"devops-agent/internal/identity"
)

func (p *Client) NormalizeCI() error {
	p.CI.Provider = strings.ToLower(strings.TrimSpace(p.CI.Provider))
	p.CI.URL = strings.TrimSpace(p.CI.URL)
	p.CI.Job = strings.TrimSpace(p.CI.Job)
	p.CI.Workflow = strings.TrimSpace(p.CI.Workflow)
	p.CI.Ref = strings.TrimSpace(p.CI.Ref)
	if p.CI.Workflow != "" && !WorkflowName.MatchString(p.CI.Workflow) {
		return errors.New("构建工作流文件名无效，例如 build.yml")
	}
	p.CI.User = strings.TrimSpace(p.CI.User)
	p.CI.Token = strings.TrimSpace(p.CI.Token)
	p.CI.BranchParam = strings.TrimSpace(p.CI.BranchParam)
	p.GitHubToken = strings.TrimSpace(p.GitHubToken)
	switch p.CI.Provider {
	case "":
		// 旧配置可能只填了 Jenkins 地址/作业而未写 provider。
		if p.CI.URL != "" || p.CI.Job != "" {
			p.CI.Provider = "jenkins"
		} else {
			p.CI.Provider = "github"
		}
	case "github", "jenkins":
	default:
		return errors.New("CI 平台仅支持 github 或 jenkins")
	}
	if p.CI.Provider == "github" && p.Repository != "" && (!repoName.MatchString(p.Repository) || strings.Contains(p.Repository, "..")) {
		return errors.New("GitHub 仓库格式为 owner/repo")
	}
	if p.CI.Provider == "jenkins" {
		// Jenkins 的构建与发布判定不依赖 GitHub，忽略残留的仓库与 Token 引用。
		p.Repository, p.GitHubToken = "", ""
		if p.CI.URL == "" {
			return errors.New("请填写 Jenkins 地址")
		}
		if err := httpclient.ValidateEndpoint(p.CI.URL); err != nil {
			return err
		}
		if !ValidJobPath(p.CI.Job) {
			return errors.New("Jenkins 默认构建作业路径无效")
		}
		if p.CI.BranchParam != "" {
			if !identity.LabelValue.MatchString(p.CI.BranchParam) {
				return errors.New("Jenkins 分支参数名无效")
			}
			switch p.CI.BranchParam {
			case "operation_id", "environment", "expected_digest", "target_digest", "operation":
				return errors.New("Jenkins 分支参数名与发布参数冲突")
			}
		}
		// Jenkins 核心只在 Basic 认证里校验 API Token，必须先按用户名取用户再比对 Token。
		if p.CI.Token != "" && p.CI.User == "" {
			return errors.New("填写 API Token 时必须填写 Jenkins 用户名")
		}
		if len([]rune(p.CI.User)) > 200 {
			return errors.New("Jenkins 用户名过长")
		}
	}
	return nil
}
func (p Client) Provider() string {
	if p.CI.Provider == "jenkins" || (p.CI.Provider == "" && (p.CI.URL != "" || p.CI.Job != "")) {
		return "jenkins"
	}
	return "github"
}
