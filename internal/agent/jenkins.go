package agent

import (
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// jobPathPattern 限定 Jenkins 作业路径：用 / 分隔的文件夹和作业名，允许空格与非 ASCII 名称。
// 每段在拼接 API 地址时都会转义；多分支 Pipeline 的分支名作为最后一个路径段追加。
var (
	jobPathPattern = regexp.MustCompile(`^[^/\x00-\x1f]+(?:/[^/\x00-\x1f]+)*$`)
)

// validJobPath 排除 . 和 .. 段，避免把作业路径拼进 API 地址时跳出预期层级。
func validJobPath(job string) bool {
	if !jobPathPattern.MatchString(job) {
		return false
	}
	for _, seg := range strings.Split(job, "/") {
		if seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

var (
	errJenkinsNotFound = errors.New("Jenkins 资源不存在")
	errNoMatch         = errors.New("尚未找到对应运行")
)

var jenkinsFailureMarkers = []string{
	"##[error]", "hudson.abortexception", "build failed", "compilation error",
	"error ts", "npm err!", "assertionerror", "--- fail:", "fatal error", "fatal:",
	"error:", "exception", "failed to connect", "permission denied", "timed out",
}

// jenkinsBuildTree 是一次性取回构建判定所需字段的 tree 查询。
const jenkinsBuildTree = "number,queueId,result,building,duration,timestamp,url,displayName,fullDisplayName,_class," +
	"artifacts[fileName,relativePath],changeSets[items[commitId]]," +
	"actions[parameters[name,value],lastBuiltRevision[SHA1,branch[name]],causes[shortDescription]]"

type jenkinsParameter struct {
	Name  string
	Value any
}
type jenkinsAction struct {
	Parameters        []jenkinsParameter `json:"parameters"`
	LastBuiltRevision struct {
		SHA1   string `json:"SHA1"`
		Branch []struct {
			Name string `json:"name"`
		} `json:"branch"`
	} `json:"lastBuiltRevision"`
	Causes []struct {
		UserName         string `json:"userName"`
		ShortDescription string `json:"shortDescription"`
	} `json:"causes"`
}
type jenkinsBuild struct {
	QueueID         int64  `json:"queueId"`
	Class           string `json:"_class"`
	Number          int64  `json:"number"`
	Result          string `json:"result"`
	Building        bool   `json:"building"`
	Duration        int64  `json:"duration"`
	Timestamp       int64  `json:"timestamp"`
	URL             string `json:"url"`
	DisplayName     string `json:"displayName"`
	FullDisplayName string `json:"fullDisplayName"`
	Artifacts       []struct {
		FileName     string `json:"fileName"`
		RelativePath string `json:"relativePath"`
	} `json:"artifacts"`
	ChangeSets []struct {
		Items []struct {
			CommitID string `json:"commitId"`
		} `json:"items"`
	} `json:"changeSets"`
	Actions []jenkinsAction `json:"actions"`
}

// jenkinsRef 指向一次具体构建。JobURL 与 BuildURL 保留 Jenkins 的转义形式，
// 这样多分支作业中经 URL 转义的分支名不会在拼接 API 地址时被破坏。
type jenkinsRef struct {
	JobPath  string
	JobName  string
	JobURL   string
	BuildURL string
	Number   int64
}

type jenkinsClient struct {
	base, user, token string
	crumbField, crumb string
	crumbLoaded       bool
}

// buildJobPath 返回环境对应的构建作业路径。多分支作业由基础路径和分支名组成；
// BuildWorkflow 留空时使用平台登记的默认构建作业完整路径。
func (c CIConfig) buildJobPath(env Environment) string {
	if env.BuildWorkflow == "" {
		return c.Job
	}
	if c.Multibranch {
		return env.BuildWorkflow + "/" + env.Ref
	}
	return env.BuildWorkflow
}

func anyString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	case nil:
		return ""
	default:
		b, _ := json.Marshal(x)
		return string(b)
	}
}
func actionsParameter(actions []jenkinsAction, name string) string {
	for _, a := range actions {
		for _, p := range a.Parameters {
			if p.Name == name {
				return anyString(p.Value)
			}
		}
	}
	return ""
}
func (b jenkinsBuild) parameter(name string) string { return actionsParameter(b.Actions, name) }
func (b jenkinsBuild) sha() string {
	for _, a := range b.Actions {
		if a.LastBuiltRevision.SHA1 != "" {
			return a.LastBuiltRevision.SHA1
		}
	}
	for i := len(b.ChangeSets) - 1; i >= 0; i-- {
		items := b.ChangeSets[i].Items
		if len(items) > 0 {
			return items[len(items)-1].CommitID
		}
	}
	return ""
}
func (b jenkinsBuild) status() string {
	if b.Building {
		return "in_progress"
	}
	if b.Result == "" {
		return "queued"
	}
	return "completed"
}
func (b jenkinsBuild) conclusion() string {
	switch b.Result {
	case "SUCCESS":
		return "success"
	case "FAILURE", "UNSTABLE":
		return "failure"
	case "ABORTED":
		return "cancelled"
	case "NOT_BUILT":
		return "skipped"
	case "":
		return ""
	default:
		return strings.ToLower(b.Result)
	}
}
func (b jenkinsBuild) finishedAt() string {
	if b.Building || b.Result == "" || b.Timestamp <= 0 {
		return ""
	}
	end := b.Timestamp + max(b.Duration, 0)
	return time.UnixMilli(end).UTC().Format(time.RFC3339Nano)
}

func normalizeRef(s string) string {
	s = strings.TrimSpace(s)
	for _, prefix := range []string{"refs/heads/", "refs/remotes/origin/", "remotes/origin/", "origin/", "*/"} {
		s = strings.TrimPrefix(s, prefix)
	}
	return s
}

func (p Platform) jenkinsBranch(b jenkinsBuild, ref jenkinsRef) string {
	if p.CI.BranchParam != "" {
		if v := b.parameter(p.CI.BranchParam); v != "" {
			return normalizeRef(v)
		}
	}
	for _, name := range []string{"BRANCH_NAME", "GIT_BRANCH", "BRANCH", "CHANGE_BRANCH", "ghprbSourceBranch"} {
		if v := b.parameter(name); v != "" {
			return normalizeRef(v)
		}
	}
	for _, a := range b.Actions {
		for _, br := range a.LastBuiltRevision.Branch {
			if v := normalizeRef(br.Name); v != "" {
				return v
			}
		}
	}
	if p.CI.Multibranch {
		if branch, err := url.PathUnescape(ref.JobName); err == nil {
			return branch
		}
		return ref.JobName
	}
	return ""
}

func jenkinsRun(b jenkinsBuild, job, branch, fallbackURL, base string) Run {
	u := b.URL
	if u == "" || !underBase(base, u) {
		u = fallbackURL
	}
	name := b.FullDisplayName
	if name == "" {
		name = b.DisplayName
	}
	if name == "" {
		name = "构建 #" + strconv.FormatInt(b.Number, 10)
	}
	return Run{QueueID: b.QueueID, ID: b.Number, URL: u, SHA: b.sha(), Status: b.status(), Conclusion: b.conclusion(), Title: b.DisplayName, Branch: branch, Name: name, Path: job, UpdatedAt: b.finishedAt()}
}
