package ci

import (
	"regexp"
)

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
var WorkflowName = regexp.MustCompile(`^[\w-]+\.ya?ml$`)
