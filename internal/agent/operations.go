package agent

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Project-owned YAML suggests bindings. Only the user's saved copy can authorize a call.
// Environment 绑定一个 K8s 工作负载。Namespace/WorkloadKind/Workload/Container
// 任一非空即启用 Kubernetes 直连发布。
type Environment struct {
	ImageContainer                                                                    string
	Images                                                                            []string // Reusable deployment image candidates, maintained independently of CI scripts.
	ObservationTimeoutMinutes, RolloutTimeoutMinutes                                  int      `json:",omitempty"`
	BuildWorkflow, PromoteFrom                                                        string
	Name, Service, Ref                                                                string
	Namespace, WorkloadKind, Workload, Container                                      string
	Kubeconfig, KubeContext                                                           string
	Manifests                                                                         []string
	CurrentDigestQuery, ErrorRateQuery, RequestCountQuery, LatencyQuery, SuccessQuery string
	MinRequests, MaxErrorRate, MaxLatency, MinSuccess                                 float64
	WindowMinutes                                                                     int
	// 观测检查项。非空时优先于上面的旧版四条查询字段。
	Checks                 []Check
	Labels                 map[string]string
	Recovery               []string
	AllowAgent, AllowAdhoc bool
}

// CIConfig 选择流水线平台并保存连接参数。Provider 为空时按 GitHub Actions 处理，
// 以兼容旧的项目绑定；Jenkins 的 API Token 只保存在本地凭据文件里。
type CIConfig struct {
	Provider      string
	Workflow, Ref string
	URL, Job      string
	User, Token   string
	BranchParam   string
	Multibranch   bool
}
type Platform struct {
	Revision                                                  string `json:",omitempty" yaml:"-"`
	Repository, GitHubToken, Prometheus, Loki, TelemetryToken string
	CI                                                        CIConfig
	Kubeconfig, KubeContext                                   string
	Connections                                               []Connection
	Environments                                              []Environment
}
type Run struct {
	QueueID int64 `json:"queue_id,omitempty"`
	Actor   struct {
		Login string `json:"login"`
	} `json:"actor"`
	CreatedAt  string `json:"created_at"`
	Path       string `json:"path"`
	UpdatedAt  string `json:"updated_at"`
	ID         int64  `json:"id"`
	URL        string `json:"html_url"`
	SHA        string `json:"head_sha"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	Title      string `json:"display_title"`
	Branch     string `json:"head_branch"`
	Name       string `json:"name"`
}
type CIReport struct {
	Run       Run
	Failures  []string
	Artifacts []Artifact
	Notes     []string
	Current   bool
}
type Artifact struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Digest  string `json:"digest"`
	Expired bool   `json:"expired"`
}

var repoName = regexp.MustCompile(`^[\w.-]+/[\w.-]+$`)
var workflowName = regexp.MustCompile(`^[\w-]+\.ya?ml$`)
var shaDigest = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)
var labelValue = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,120}$`)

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
	p.GitHubToken = tokens[projectTokenKey(project, "github")]
	p.CI.Token = tokens[projectTokenKey(project, "ci")]
	p.TelemetryToken = tokens[projectTokenKey(project, "telemetry")]
	for i := range p.Connections {
		c := &p.Connections[i]
		key := connectionTokenKey(project, c.ID)
		c.Token = tokens[key]
		h, err := decodeHeaders(tokens[key+":headers"], c.Token)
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
		if err := validSecret(v); err != nil {
			return err
		}
	}
	values := map[string]string{
		projectTokenKey(project, "github"):    p.GitHubToken,
		projectTokenKey(project, "ci"):        p.CI.Token,
		projectTokenKey(project, "telemetry"): p.TelemetryToken,
	}
	for _, c := range p.Connections {
		if err := validSecret(c.Token); err != nil {
			return err
		}
		key := connectionTokenKey(project, c.ID)
		values[key] = c.Token
		values[key+":headers"] = encodeHeaders(c.Headers)
	}
	p.clearTokens()
	p.Revision = id()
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
		if err := validateEndpoint(p.CI.URL); err != nil {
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
			if err := validateEndpoint(raw); err != nil {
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
				if !safePath(rel) || seenManifest[rel] || (strings.ToLower(filepath.Ext(rel)) != ".yaml" && strings.ToLower(filepath.Ext(rel)) != ".yml") {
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
func requestWithToken(ctx context.Context, method, endpoint, secret string, input, output any) error {
	return requestWithClient(ctx, &http.Client{Timeout: 25 * time.Second, CheckRedirect: noRedirect}, method, endpoint, secret, input, output)
}
func requestWithClient(ctx context.Context, client *http.Client, method, endpoint, secret string, input, output any) error {
	var body io.Reader
	if input != nil {
		b, err := json.Marshal(input)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	r, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return err
	}
	if secret != "" {
		r.Header.Set("Authorization", "Bearer "+secret)
	}
	r.Header.Set("Accept", "application/json")
	r.Header.Set("Content-Type", "application/json")
	res, err := client.Do(r)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return fmt.Errorf("%s %s 返回 HTTP %d", method, r.URL.Path, res.StatusCode)
	}
	if output == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(output)
}
func (p Platform) github(ctx context.Context, method, path string, body, out any) error {
	if !repoName.MatchString(p.Repository) {
		return errors.New("请先登记 GitHub 仓库")
	}
	return requestWithToken(ctx, method, "https://api.github.com/repos/"+p.Repository+path, p.GitHubToken, body, out)
}
func parseRun(repo, input string) (int64, error) {
	if strings.HasPrefix(input, "https://") {
		prefix := "https://github.com/" + repo + "/actions/runs/"
		if !strings.HasPrefix(input, prefix) {
			return 0, errors.New("运行链接不属于登记仓库")
		}
		input = strings.Split(strings.TrimPrefix(input, prefix), "/")[0]
	}
	n, err := strconv.ParseInt(input, 10, 64)
	if err != nil || n <= 0 {
		return 0, errors.New("运行 ID 无效")
	}
	return n, nil
}
func (p Platform) inspectCI(ctx context.Context, input string) (CIReport, error) {
	if p.ciProvider() == "jenkins" {
		return p.inspectJenkins(ctx, input)
	}
	var out CIReport
	id, err := parseRun(p.Repository, input)
	if err != nil {
		return out, err
	}
	base := fmt.Sprintf("/actions/runs/%d", id)
	if err = p.github(ctx, "GET", base, nil, &out.Run); err != nil {
		return out, err
	}
	var head struct{ SHA string }
	if err = p.github(ctx, "GET", "/commits/"+url.PathEscape(out.Run.Branch), nil, &head); err != nil {
		return out, err
	}
	out.Current = head.SHA == out.Run.SHA
	for page := 1; page <= 10; page++ {
		var jobs struct {
			Jobs []struct {
				ID               int64
				Name, Conclusion string
				Steps            []struct{ Name, Conclusion string }
			}
		}
		if err = p.github(ctx, "GET", fmt.Sprintf("%s/jobs?per_page=100&page=%d", base, page), nil, &jobs); err != nil {
			return out, err
		}
		for _, j := range jobs.Jobs {
			if j.Conclusion == "failure" {
				failure := j.Name
				for _, s := range j.Steps {
					if s.Conclusion == "failure" {
						failure += " / " + s.Name
						break
					}
				}
				if j.ID != 0 {
					msg, err := p.jobError(ctx, j.ID)
					if err != nil {
						failure += " · 日志不可用"
					} else if msg != "" {
						failure += " · " + classifyCI(msg) + "\n" + msg
					}
				}
				out.Failures = append(out.Failures, failure)
			}
		}
		if len(jobs.Jobs) < 100 {
			break
		}
	}
	var artifacts struct{ Artifacts []Artifact }
	err = p.github(ctx, "GET", base+"/artifacts?per_page=100", nil, &artifacts)
	out.Artifacts = artifacts.Artifacts
	return out, err
}
func (e *Engine) InspectCI(project, input string) (CIReport, error) {
	p, err := e.Platform(project)
	if err != nil {
		return CIReport{}, err
	}
	ctx, c := context.WithTimeout(context.Background(), time.Minute)
	defer c()
	return p.inspectCI(ctx, input)
}

type Observation struct {
	At, Service, Environment              string
	Minutes                               int
	Digest                                string
	Requests, ErrorRate, Latency, Success float64
	Healthy, Configured                   bool
	Logs                                  json.RawMessage
	Issues                                []string
}

func (p Platform) metric(ctx context.Context, query string, at time.Time) (map[string]string, string, error) {
	if p.Prometheus == "" || query == "" {
		return nil, "", errors.New("未配置指标查询")
	}
	var res struct {
		Status string
		Data   struct {
			Result []struct {
				Metric map[string]string
				Value  []json.RawMessage
			}
		}
	}
	params := url.Values{"query": {query}, "time": {strconv.FormatInt(at.Unix(), 10)}}
	err := requestWithToken(ctx, "GET", strings.TrimRight(p.Prometheus, "/")+"/api/v1/query?"+params.Encode(), p.TelemetryToken, nil, &res)
	if err != nil {
		return nil, "", err
	}
	if res.Status != "success" || len(res.Data.Result) != 1 || len(res.Data.Result[0].Value) != 2 {
		return nil, "", errors.New("指标查询需要返回一条有效样本")
	}
	v := res.Data.Result[0]
	var value string
	err = json.Unmarshal(v.Value[1], &value)
	return v.Metric, value, err
}
func (p Platform) observe(ctx context.Context, env Environment, at time.Time, withLogs bool) Observation {
	o := Observation{At: at.UTC().Format(time.RFC3339), Service: env.Service, Environment: env.Name, Minutes: env.WindowMinutes}
	q := func(raw string) string {
		return strings.NewReplacer("$service", env.Service, "$environment", env.Name, "$window", fmt.Sprintf("%dm", env.WindowMinutes)).Replace(raw)
	}
	if env.CurrentDigestQuery != "" {
		labels, _, err := p.metric(ctx, q(env.CurrentDigestQuery), at)
		if err != nil || !shaDigest.MatchString(labels["digest"]) {
			o.Issues = append(o.Issues, "无法确认运行版本")
		} else {
			o.Digest = labels["digest"]
		}
	}
	o.Configured = env.RequestCountQuery != "" || env.ErrorRateQuery != "" || env.LatencyQuery != "" || env.SuccessQuery != ""
	for _, v := range []struct {
		name, query string
		dest        *float64
	}{{"请求数", env.RequestCountQuery, &o.Requests}, {"错误率", env.ErrorRateQuery, &o.ErrorRate}, {"延迟", env.LatencyQuery, &o.Latency}, {"业务成功率", env.SuccessQuery, &o.Success}} {
		if v.query == "" {
			continue
		}
		_, str, err := p.metric(ctx, q(v.query), at)
		if err == nil {
			*v.dest, err = strconv.ParseFloat(str, 64)
			if math.IsNaN(*v.dest) || math.IsInf(*v.dest, 0) || *v.dest < 0 || ((v.name == "错误率" || v.name == "业务成功率") && *v.dest > 1) {
				err = errors.New("无有效值")
				*v.dest = 0
			}
		}
		if err != nil {
			o.Issues = append(o.Issues, v.name+"："+err.Error())
		}
	}
	if withLogs && p.Loki != "" {
		params := url.Values{"query": {fmt.Sprintf(`{service=%q,environment=%q}`, env.Service, env.Name)}, "start": {strconv.FormatInt(at.Add(-time.Duration(env.WindowMinutes)*time.Minute).UnixNano(), 10)}, "end": {strconv.FormatInt(at.UnixNano(), 10)}, "limit": {"30"}}
		var logs json.RawMessage
		err := requestWithToken(ctx, "GET", strings.TrimRight(p.Loki, "/")+"/loki/api/v1/query_range?"+params.Encode(), p.TelemetryToken, nil, &logs)
		if err != nil {
			o.Issues = append(o.Issues, err.Error())
		} else {
			o.Logs = json.RawMessage(redact(string(logs)))
		}
	}
	if o.Configured {
		o.Healthy = len(o.Issues) == 0 && o.Requests >= env.MinRequests && o.ErrorRate <= env.MaxErrorRate && o.Success >= env.MinSuccess && o.Latency <= env.MaxLatency
	} else {
		o.Healthy = len(o.Issues) == 0
	}
	return o
}
