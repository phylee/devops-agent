package agent

import (
	"context"
	"regexp"
	"time"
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

func (e *Engine) InspectCI(project, input string) (CIReport, error) {
	p, err := e.Platform(project)
	if err != nil {
		return CIReport{}, err
	}
	ctx, c := context.WithTimeout(context.Background(), time.Minute)
	defer c()
	return p.inspectCI(ctx, input)
}
