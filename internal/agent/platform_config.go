package agent

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	yaml "gopkg.in/yaml.v3"

	"devops-agent/internal/credential"
	"devops-agent/internal/httpclient"
	"devops-agent/internal/identity"
	"devops-agent/internal/workspace"
)

// Platform 读取项目平台配置并回填凭据。凭据保存在 config/tokens.json，
// 不会进入 SQLite、发布记录或模型上下文。
func (e *Engine) Platform(project string) (Platform, error) {
	e.platformMu.Lock()
	defer e.platformMu.Unlock()
	return e.readPlatform(project)
}
func (e *Engine) readPlatform(project string) (Platform, error) {
	p, err := get[Platform](e, "platform", project)
	if err == sql.ErrNoRows {
		return Platform{}, nil
	}
	if err != nil {
		return p, err
	}
	tokens, err := e.readTokens()
	if err != nil {
		return p, err
	}
	err = p.fillTokens(project, tokens)
	return p, err
}

// fillTokens 把凭据文件里的值回填到平台配置。
func (p *Platform) fillTokens(project string, tokens map[string]string) error {
	p.GitHubToken = tokens[credential.ProjectTokenKey(project, "github")]
	p.CI.Token = tokens[credential.ProjectTokenKey(project, "ci")]
	p.TelemetryToken = tokens[credential.ProjectTokenKey(project, "telemetry")]
	for i := range p.Connections {
		c := &p.Connections[i]
		key := credential.ConnectionTokenKey(project, c.ID)
		c.Token = tokens[key]
		h, err := httpclient.DecodeHeaders(tokens[key+":headers"], c.Token)
		if err != nil {
			return err
		}
		c.Headers = h
	}
	return nil
}

// clearTokens 清空平台配置里的凭据。连接切片先复制一份，避免把调用方持有的凭据一并清掉。
func (p *Platform) clearTokens() {
	p.GitHubToken, p.CI.Token, p.TelemetryToken = "", "", ""
	p.Connections = append([]Connection(nil), p.Connections...)
	for i := range p.Connections {
		p.Connections[i].Token = ""
		p.Connections[i].Headers = nil
	}
}

// policyHash 只覆盖发布相关配置，不含凭据：轮换 Token 不会让待审批的发布失效。
func (p Platform) policyHash() string {
	p.clearTokens()
	p.Revision = ""
	return hashValue(p)
}

// savePlatform 把平台配置写入 SQLite，凭据单独写进凭据文件。
func (e *Engine) savePlatform(project string, p Platform) error {
	for _, v := range []string{p.GitHubToken, p.CI.Token, p.TelemetryToken} {
		if err := credential.ValidSecret(v); err != nil {
			return err
		}
	}
	values := map[string]string{
		credential.ProjectTokenKey(project, "github"):    p.GitHubToken,
		credential.ProjectTokenKey(project, "ci"):        p.CI.Token,
		credential.ProjectTokenKey(project, "telemetry"): p.TelemetryToken,
	}
	for _, c := range p.Connections {
		if err := credential.ValidSecret(c.Token); err != nil {
			return err
		}
		key := credential.ConnectionTokenKey(project, c.ID)
		values[key] = c.Token
		values[key+":headers"] = httpclient.EncodeHeaders(c.Headers)
	}
	p.clearTokens()
	p.Revision = identity.NewID()
	return e.commitPlatform(project, p, values)
}
func SuggestedPlatform(path string) (Platform, error) {
	f := filepath.Join(path, ".devops-agent.yaml")
	info, err := os.Lstat(f)
	if err != nil {
		return Platform{}, err
	}
	if !info.Mode().IsRegular() || info.Size() > 65536 {
		return Platform{}, errors.New("项目配置应为小于 64 KiB 的普通文件")
	}
	b, err := os.ReadFile(f)
	if err != nil {
		return Platform{}, err
	}
	var cfg struct {
		Platform Platform `yaml:"platform"`
	}
	err = yaml.Unmarshal(b, &cfg)
	return cfg.Platform, err
}
func (e *Engine) SavePlatform(project string, p Platform) error {
	e.platformMu.Lock()
	defer e.platformMu.Unlock()
	return e.validateAndSave(project, p)
}
func (p *Platform) normalizeCI() error {
	p.CI.Provider = strings.ToLower(strings.TrimSpace(p.CI.Provider))
	p.CI.URL = strings.TrimSpace(p.CI.URL)
	p.CI.Job = strings.TrimSpace(p.CI.Job)
	p.CI.Workflow = strings.TrimSpace(p.CI.Workflow)
	p.CI.Ref = strings.TrimSpace(p.CI.Ref)
	if p.CI.Workflow != "" && !workflowName.MatchString(p.CI.Workflow) {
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
		if !validJobPath(p.CI.Job) {
			return errors.New("Jenkins 默认构建作业路径无效")
		}
		if p.CI.BranchParam != "" {
			if !labelValue.MatchString(p.CI.BranchParam) {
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
func (e *Engine) validateAndSave(project string, p Platform) error {
	if err := p.normalizeCI(); err != nil {
		return err
	}
	p.TelemetryToken = strings.TrimSpace(p.TelemetryToken)
	for _, raw := range []string{p.Prometheus, p.Loki} {
		if raw != "" {
			if err := httpclient.ValidateEndpoint(raw); err != nil {
				return err
			}
		}
	}
	if strings.TrimSpace(p.Kubeconfig) != "" {
		if _, err := kubeconfigPath(p.Kubeconfig); err != nil {
			return err
		}
	}
	p.KubeContext = strings.TrimSpace(p.KubeContext)
	if len([]rune(p.KubeContext)) > 253 {
		return errors.New("Kube Context 名称过长")
	}
	seen := map[string]bool{}
	for _, v := range p.Environments {
		if !labelValue.MatchString(v.Name) || !labelValue.MatchString(v.Service) || seen[v.Name] || v.WindowMinutes < 1 || v.WindowMinutes > 1440 {
			return errors.New("请检查环境名称、服务名和观测窗口")
		}
		if v.MinRequests < 0 || v.MaxErrorRate < 0 || v.MaxErrorRate > 1 || v.MinSuccess < 0 || v.MinSuccess > 1 || v.MaxLatency < 0 {
			return errors.New("请检查健康阈值")
		}
		deploy := kubeDeploy(v)
		if kubeDeploy(v) {
			explicit := v.WorkloadKind != "" || v.Workload != "" || v.Container != ""
			if explicit {
				if (v.WorkloadKind != "Deployment" && v.WorkloadKind != "StatefulSet") || !subdomainName.MatchString(v.Workload) || !labelNameRE.MatchString(v.Container) {
					return fmt.Errorf("环境 %s 的工作负载类型、工作负载名或容器名无效", v.Name)
				}
			} else if len(v.Manifests) == 0 {
				return fmt.Errorf("环境 %s 需要提供 YAML 清单文件", v.Name)
			}
			if v.Namespace != "" && !labelNameRE.MatchString(v.Namespace) {
				return fmt.Errorf("环境 %s 的命名空间无效", v.Name)
			}
			if strings.TrimSpace(v.Kubeconfig) != "" {
				if _, err := kubeconfigPath(v.Kubeconfig); err != nil {
					return fmt.Errorf("环境 %s 的 kubeconfig 不可用: %w", v.Name, err)
				}
			}
			if len([]rune(strings.TrimSpace(v.KubeContext))) > 253 {
				return fmt.Errorf("环境 %s 的 Kube Context 名称过长", v.Name)
			}
			if len(v.Manifests) > 20 {
				return errors.New("单个环境最多配置 20 个清单文件")
			}
			seenManifest := map[string]bool{}
			for _, raw := range v.Manifests {
				rel := filepath.Clean(raw)
				if !workspace.SafePath(rel) || seenManifest[rel] || (strings.ToLower(filepath.Ext(rel)) != ".yaml" && strings.ToLower(filepath.Ext(rel)) != ".yml") {
					return fmt.Errorf("环境 %s 的清单路径无效: %s", v.Name, raw)
				}
				info, err := os.Stat(filepath.Join(project, rel))
				if err != nil || !info.Mode().IsRegular() || info.Size() > 512<<10 {
					return fmt.Errorf("环境 %s 的清单不可用: %s", v.Name, raw)
				}
				seenManifest[rel] = true
			}
			if v.BuildWorkflow != "" {
				if p.CI.Provider == "github" && !workflowName.MatchString(v.BuildWorkflow) {
					return errors.New("请检查构建工作流文件名")
				}
				if p.CI.Provider == "jenkins" && !validJobPath(v.BuildWorkflow) {
					return errors.New("请登记有效的 Jenkins 构建作业路径")
				}
			}
		}
		legacy := v.CurrentDigestQuery != "" || v.ErrorRateQuery != "" || v.RequestCountQuery != "" || v.LatencyQuery != "" || v.SuccessQuery != ""
		if !deploy && !legacy && len(v.Checks) == 0 {
			return fmt.Errorf("环境 %s 未配置发布目标或观测检查项", v.Name)
		}
		if legacy && len(v.Checks) == 0 {
			if (v.RequestCountQuery != "" && v.MinRequests <= 0) || (v.LatencyQuery != "" && v.MaxLatency <= 0) {
				return errors.New("请检查请求数与延迟阈值")
			}
		}
		if v.ObservationTimeoutMinutes != 0 && (v.ObservationTimeoutMinutes < v.WindowMinutes || v.ObservationTimeoutMinutes > 10080) {
			return errors.New("观察超时须至少覆盖一个窗口，最长七天")
		}
		if v.RolloutTimeoutMinutes != 0 && (v.RolloutTimeoutMinutes < 1 || v.RolloutTimeoutMinutes > 1440) {
			return errors.New("部署超时须在 1–1440 分钟之间")
		}
		seen[v.Name] = true
	}
	if err := validateObservability(p); err != nil {
		return err
	}
	return e.savePlatform(project, p)
}
func (p Platform) ciProvider() string {
	if p.CI.Provider == "jenkins" || (p.CI.Provider == "" && (p.CI.URL != "" || p.CI.Job != "")) {
		return "jenkins"
	}
	return "github"
}
func (p Platform) environment(name string) (Environment, error) {
	for _, v := range p.Environments {
		if v.Name == name {
			return v, nil
		}
	}
	return Environment{}, errors.New("环境未登记")
}
