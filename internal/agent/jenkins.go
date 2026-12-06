package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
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
	branchSegment  = regexp.MustCompile(`^[\w.-]+$`)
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
const jenkinsBuildTree = "number,result,building,duration,timestamp,url,displayName,fullDisplayName,_class," +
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
		ShortDescription string `json:"shortDescription"`
	} `json:"causes"`
}
type jenkinsBuild struct {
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
type jenkinsQueueItem struct {
	ID         int64  `json:"id"`
	URL        string `json:"url"`
	Cancelled  bool   `json:"cancelled"`
	Executable *struct {
		Number int64  `json:"number"`
		URL    string `json:"url"`
	} `json:"executable"`
	Task struct {
		URL string `json:"url"`
	} `json:"task"`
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
func (c CIConfig) deployJobPath(env Environment) string {
	if c.Multibranch {
		return env.Workflow + "/" + env.Ref
	}
	return env.Workflow
}

func (p Platform) jenkins(ctx context.Context) (*jenkinsClient, error) {
	base := strings.TrimRight(strings.TrimSpace(p.CI.URL), "/")
	if base == "" {
		return nil, errors.New("请先登记 Jenkins 地址")
	}
	if err := validateEndpoint(base); err != nil {
		return nil, err
	}
	token, err := key(ctx, p.CI.Key)
	if err != nil {
		return nil, err
	}
	return &jenkinsClient{base: base, user: p.CI.User, token: token}, nil
}

func jenkinsJobPathURL(job string) string {
	var b strings.Builder
	for _, seg := range strings.Split(job, "/") {
		b.WriteString("/job/")
		b.WriteString(url.PathEscape(seg))
	}
	return b.String()
}
func (c *jenkinsClient) jobURL(job string) string {
	return c.base + jenkinsJobPathURL(job)
}
func (c *jenkinsClient) buildURL(jobURL string, number int64) string {
	return strings.TrimRight(jobURL, "/") + "/" + strconv.FormatInt(number, 10) + "/"
}
func (c *jenkinsClient) resolve(raw string) string {
	base, err := url.Parse(c.base)
	if err != nil || raw == "" {
		return ""
	}
	u, err := base.Parse(raw)
	if err != nil || u.User != nil || !strings.EqualFold(u.Scheme, base.Scheme) || !strings.EqualFold(u.Host, base.Host) {
		return ""
	}
	return u.String()
}

// underBase 要求目标 url 与登记地址同源，并位于其上下文路径之下，
// 避免把 Jenkins 凭据发送到同一主机上的其他路径。
func underBase(base, raw string) bool {
	b, err := url.Parse(base)
	u, err2 := url.Parse(raw)
	if err != nil || err2 != nil || u.User != nil {
		return false
	}
	if !strings.EqualFold(u.Scheme, b.Scheme) || !strings.EqualFold(u.Host, b.Host) {
		return false
	}
	prefix := strings.TrimRight(b.EscapedPath(), "/")
	if prefix == "" {
		return true
	}
	path := u.EscapedPath()
	return path == prefix || strings.HasPrefix(path, prefix+"/")
}

func (c *jenkinsClient) do(ctx context.Context, method, endpoint string, body []byte) (*http.Response, error) {
	var in io.Reader
	if body != nil {
		in = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, in)
	if err != nil {
		return nil, err
	}
	if c.user != "" && c.token != "" {
		req.SetBasicAuth(c.user, c.token)
	} else if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	req.Header.Set("Accept", "application/json")
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=UTF-8")
	}
	if method != "GET" && c.crumb != "" {
		req.Header.Set(c.crumbField, c.crumb)
	}
	return (&http.Client{Timeout: 25 * time.Second, CheckRedirect: noRedirect}).Do(req)
}
func (c *jenkinsClient) getJSON(ctx context.Context, endpoint string, out any) error {
	res, err := c.do(ctx, "GET", endpoint, nil)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return errJenkinsNotFound
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return fmt.Errorf("Jenkins 返回 HTTP %d", res.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(out)
}

// ensureCrumb 读取 CSRF token。部分 Jenkins 关闭了 crumb 校验，失败时直接继续。
func (c *jenkinsClient) ensureCrumb(ctx context.Context) {
	if c.crumbLoaded {
		return
	}
	c.crumbLoaded = true
	var v struct {
		Crumb             string `json:"crumb"`
		CrumbRequestField string `json:"crumbRequestField"`
	}
	if err := c.getJSON(ctx, c.base+"/crumbIssuer/api/json", &v); err != nil {
		return
	}
	if v.Crumb != "" && v.CrumbRequestField != "" {
		c.crumbField, c.crumb = v.CrumbRequestField, v.Crumb
	}
}
func (c *jenkinsClient) post(ctx context.Context, endpoint string) (*http.Response, error) {
	c.ensureCrumb(ctx)
	res, err := c.do(ctx, "POST", endpoint, nil)
	if err != nil {
		return nil, err
	}
	if res.StatusCode < 200 || res.StatusCode >= 400 {
		defer res.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(res.Body, 2048))
		if msg := strings.TrimSpace(redact(string(b))); msg != "" {
			return nil, fmt.Errorf("Jenkins 返回 HTTP %d：%s", res.StatusCode, msg)
		}
		return nil, fmt.Errorf("Jenkins 返回 HTTP %d", res.StatusCode)
	}
	return res, nil
}
func (c *jenkinsClient) buildAt(ctx context.Context, buildURL string) (jenkinsBuild, error) {
	var b jenkinsBuild
	buildURL = strings.TrimRight(buildURL, "/") + "/"
	q := url.Values{"tree": {jenkinsBuildTree}}.Encode()
	err := c.getJSON(ctx, buildURL+"api/json?"+q, &b)
	return b, err
}
func (c *jenkinsClient) lastBuildNumber(ctx context.Context, jobURL string) (int64, error) {
	var v struct {
		LastBuild *struct {
			Number int64 `json:"number"`
		} `json:"lastBuild"`
	}
	q := url.Values{"tree": {"lastBuild[number]"}}.Encode()
	if err := c.getJSON(ctx, strings.TrimRight(jobURL, "/")+"/api/json?"+q, &v); err != nil {
		return 0, err
	}
	if v.LastBuild == nil {
		return 0, nil
	}
	return v.LastBuild.Number, nil
}
func (c *jenkinsClient) failedStages(ctx context.Context, buildURL string) []string {
	var v struct {
		Stages []struct {
			Name   string `json:"name"`
			Status string `json:"status"`
		} `json:"stages"`
	}
	buildURL = strings.TrimRight(buildURL, "/") + "/"
	if err := c.getJSON(ctx, buildURL+"wfapi/describe", &v); err != nil {
		return nil
	}
	out := []string{}
	for _, s := range v.Stages {
		if strings.EqualFold(s.Status, "FAILED") && s.Name != "" {
			out = append(out, s.Name)
		}
	}
	return out
}
func (c *jenkinsClient) consoleError(ctx context.Context, buildURL string) (string, error) {
	buildURL = strings.TrimRight(buildURL, "/") + "/"
	res, err := c.do(ctx, "GET", buildURL+"consoleText", nil)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("日志 HTTP %d", res.StatusCode)
	}
	scan := bufio.NewScanner(io.LimitReader(res.Body, 4<<20))
	scan.Buffer(make([]byte, 4096), 256<<10)
	for scan.Scan() {
		s := strings.TrimSpace(scan.Text())
		lower := strings.ToLower(s)
		for _, marker := range jenkinsFailureMarkers {
			if strings.Contains(lower, marker) {
				s = strings.TrimSpace(redact(s))
				if s != "" {
					return s[:min(len(s), 1024)], nil
				}
			}
		}
	}
	return "", scan.Err()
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
	return time.UnixMilli(end).UTC().Format(time.RFC3339)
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
	return Run{ID: b.Number, URL: u, SHA: b.sha(), Status: b.status(), Conclusion: b.conclusion(), Title: b.DisplayName, Branch: branch, Name: name, Path: job, UpdatedAt: b.finishedAt()}
}

func parseJenkinsBuildPath(escaped string) (jobPath, jobName, jobURL string, number int64, err error) {
	parts := strings.Split(strings.Trim(escaped, "/"), "/")
	names := []string{}
	prefix := []string{}
	job := []string{}
	for i := 0; i < len(parts); i++ {
		seg, unescapeErr := url.PathUnescape(parts[i])
		if unescapeErr != nil {
			return "", "", "", 0, errors.New("构建链接无效")
		}
		if seg == "job" {
			if i+1 >= len(parts) {
				return "", "", "", 0, errors.New("构建链接缺少作业路径")
			}
			name, unescapeErr := url.PathUnescape(parts[i+1])
			if unescapeErr != nil || name == "" || name == "." || name == ".." {
				return "", "", "", 0, errors.New("构建链接中的作业路径无效")
			}
			names = append(names, name)
			job = append(job, "job", parts[i+1])
			i++
			continue
		}
		if i == len(parts)-1 {
			if n, parseErr := strconv.ParseInt(seg, 10, 64); parseErr == nil && n > 0 {
				number = n
			}
			continue
		}
		if len(job) == 0 {
			prefix = append(prefix, parts[i])
		}
	}
	if len(names) == 0 || number == 0 {
		return "", "", "", 0, errors.New("无法从链接中识别 Jenkins 构建编号")
	}
	// 保留上下文中路径（如 /jenkins）和 view 前缀，避免拼接 API 地址时丢失。
	return strings.Join(names, "/"), names[len(names)-1], "/" + strings.Join(append(prefix, job...), "/"), number, nil
}

func (p Platform) jenkinsRef(ctx context.Context, input string) (*jenkinsClient, jenkinsRef, error) {
	c, err := p.jenkins(ctx)
	if err != nil {
		return nil, jenkinsRef{}, err
	}
	input = strings.TrimSpace(input)
	if input == "" {
		return nil, jenkinsRef{}, errors.New("请输入构建链接或编号")
	}
	if strings.HasPrefix(input, "http://") || strings.HasPrefix(input, "https://") {
		u, err := url.Parse(input)
		if err != nil {
			return nil, jenkinsRef{}, errors.New("构建链接无效")
		}
		if !underBase(p.CI.URL, input) {
			return nil, jenkinsRef{}, errors.New("构建链接不属于已登记的 Jenkins")
		}
		jobPath, jobName, escapedJobURL, number, err := parseJenkinsBuildPath(u.EscapedPath())
		if err != nil {
			return nil, jenkinsRef{}, err
		}
		jobURL := u.Scheme + "://" + u.Host + escapedJobURL
		buildURL := strings.TrimRight(jobURL, "/") + "/" + strconv.FormatInt(number, 10) + "/"
		return c, jenkinsRef{JobPath: jobPath, JobName: jobName, JobURL: jobURL, BuildURL: buildURL, Number: number}, nil
	}
	raw := strings.TrimPrefix(input, "#")
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n <= 0 {
		return nil, jenkinsRef{}, errors.New("构建编号无效")
	}
	if !validJobPath(p.CI.Job) {
		return nil, jenkinsRef{}, errors.New("请先在平台连接中登记 Jenkins 默认构建作业路径")
	}
	segments := strings.Split(p.CI.Job, "/")
	jobURL := c.jobURL(p.CI.Job)
	return c, jenkinsRef{JobPath: p.CI.Job, JobName: segments[len(segments)-1], JobURL: jobURL, BuildURL: c.buildURL(jobURL, n), Number: n}, nil
}

func (p Platform) inspectJenkins(ctx context.Context, input string) (CIReport, error) {
	var out CIReport
	c, ref, err := p.jenkinsRef(ctx, input)
	if err != nil {
		return out, err
	}
	b, err := c.buildAt(ctx, ref.BuildURL)
	if err != nil {
		return out, err
	}
	if b.Number == 0 {
		b.Number = ref.Number
	}
	branch := p.jenkinsBranch(b, ref)
	out.Run = jenkinsRun(b, ref.JobPath, branch, ref.BuildURL, p.CI.URL)
	var note string
	out.Current, note = jenkinsCurrent(ctx, c, ref, b)
	if note != "" {
		out.Notes = append(out.Notes, note)
	}
	out.Failures = p.jenkinsFailures(ctx, c, b, ref.BuildURL)
	for _, a := range b.Artifacts {
		out.Artifacts = append(out.Artifacts, Artifact{Name: a.FileName})
	}
	return out, nil
}

// jenkinsCurrent 要求该构建是作业的最新构建。判定完全使用 Jenkins 自身状态，
// 不依赖 GitHub 仓库或 Token；作业未记录提交 SHA 时给出说明。
func jenkinsCurrent(ctx context.Context, c *jenkinsClient, ref jenkinsRef, b jenkinsBuild) (bool, string) {
	latest, err := c.lastBuildNumber(ctx, ref.JobURL)
	if err != nil {
		return false, "无法读取 Jenkins 作业的最新构建，当前提交无法确认"
	}
	if latest == 0 || b.Number != latest {
		return false, ""
	}
	if b.sha() == "" {
		return true, "Jenkins 构建未记录提交 SHA，仅按最新构建判定"
	}
	return true, ""
}

func (p Platform) jenkinsFailures(ctx context.Context, c *jenkinsClient, b jenkinsBuild, buildURL string) []string {
	if b.status() != "completed" || b.conclusion() != "failure" {
		return nil
	}
	msg, err := c.consoleError(ctx, buildURL)
	if err != nil {
		msg = ""
	}
	stages := c.failedStages(ctx, buildURL)
	if len(stages) > 20 {
		stages = stages[:20]
	}
	if len(stages) == 0 {
		name := b.FullDisplayName
		if name == "" {
			name = "构建 #" + strconv.FormatInt(b.Number, 10)
		}
		if msg == "" {
			return []string{name + " · 日志不可用"}
		}
		return []string{name + " · " + classifyCI(msg) + "\n" + msg}
	}
	out := make([]string, 0, len(stages))
	for i, stage := range stages {
		if i == 0 && msg != "" {
			out = append(out, stage+" · "+classifyCI(msg)+"\n"+msg)
		} else {
			out = append(out, stage+" · 阶段失败")
		}
	}
	return out
}

func (c *jenkinsClient) postBuild(ctx context.Context, job string, params url.Values) (string, error) {
	endpoint := c.jobURL(job) + "/buildWithParameters"
	if len(params) > 0 {
		endpoint += "?" + params.Encode()
	}
	res, err := c.post(ctx, endpoint)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	return c.resolve(res.Header.Get("Location")), nil
}

func (c *jenkinsClient) findBuildByOperation(ctx context.Context, jobURL, operation string) (int64, error) {
	var v struct {
		Builds []struct {
			Number  int64           `json:"number"`
			Actions []jenkinsAction `json:"actions"`
		} `json:"builds"`
	}
	q := url.Values{"tree": {"builds[number,actions[parameters[name,value]]]{0,50}"}}.Encode()
	if err := c.getJSON(ctx, strings.TrimRight(jobURL, "/")+"/api/json?"+q, &v); err != nil {
		return 0, err
	}
	found := int64(0)
	for _, b := range v.Builds {
		if actionsParameter(b.Actions, "operation_id") != operation {
			continue
		}
		if found != 0 && found != b.Number {
			return 0, errors.New("多个远端构建匹配，需人工核对")
		}
		found = b.Number
	}
	if found == 0 {
		return 0, errNoMatch
	}
	return found, nil
}

func (c *jenkinsClient) queueItem(ctx context.Context, queueURL string) (jenkinsQueueItem, error) {
	var v jenkinsQueueItem
	q := url.Values{"tree": {"id,url,cancelled,executable[number,url],task[url],actions[parameters[name,value]]"}}.Encode()
	err := c.getJSON(ctx, strings.TrimRight(queueURL, "/")+"/api/json?"+q, &v)
	return v, err
}

func (c *jenkinsClient) findQueuedByOperation(ctx context.Context, jobURL, operation string) (jenkinsQueueItem, error) {
	var v struct {
		Items []jenkinsQueueItem `json:"items"`
	}
	q := url.Values{"tree": {"items[id,url,cancelled,executable[number,url],task[url],actions[parameters[name,value]]]"}}.Encode()
	if err := c.getJSON(ctx, c.base+"/queue/api/json?"+q, &v); err != nil {
		return jenkinsQueueItem{}, err
	}
	for _, item := range v.Items {
		if strings.TrimRight(item.Task.URL, "/") != strings.TrimRight(jobURL, "/") {
			continue
		}
		if actionsParameter(item.Actions, "operation_id") == operation {
			return item, nil
		}
	}
	return jenkinsQueueItem{}, errNoMatch
}

func (p Platform) dispatchJenkins(ctx context.Context, r Release, env Environment) (string, error) {
	c, err := p.jenkins(ctx)
	if err != nil {
		return "", err
	}
	job := p.CI.deployJobPath(env)
	if !validJobPath(job) {
		return "", errors.New("Jenkins 发布作业路径无效")
	}
	params := url.Values{
		"operation_id":    {r.ID},
		"environment":     {r.Environment},
		"expected_digest": {r.Previous},
		"target_digest":   {r.Digest},
		"operation":       {r.Kind},
	}
	if !p.CI.Multibranch && p.CI.BranchParam != "" {
		params.Set(p.CI.BranchParam, env.Ref)
	}
	return c.postBuild(ctx, job, params)
}

func (p Platform) verifyJenkinsRun(ctx context.Context, r Release, env Environment) (Run, error) {
	c, err := p.jenkins(ctx)
	if err != nil {
		return Run{}, err
	}
	job := p.CI.deployJobPath(env)
	if !validJobPath(job) {
		return Run{}, errors.New("Jenkins 发布作业路径无效")
	}
	jobURL := c.jobURL(job)
	if r.RemoteID != 0 {
		buildURL := c.buildURL(jobURL, r.RemoteID)
		b, err := c.buildAt(ctx, buildURL)
		if err == nil {
			return jenkinsRun(b, job, env.Ref, buildURL, p.CI.URL), nil
		}
		if !errors.Is(err, errJenkinsNotFound) {
			return Run{}, err
		}
	}
	if q := c.resolve(r.Queue); q != "" {
		item, err := c.queueItem(ctx, q)
		if err == nil {
			if item.Cancelled {
				return Run{}, errors.New("远端排队已取消，需要人工核对")
			}
			if item.Executable != nil && item.Executable.Number > 0 {
				buildURL := c.buildURL(jobURL, item.Executable.Number)
				b, err := c.buildAt(ctx, buildURL)
				if err != nil {
					return Run{}, err
				}
				return jenkinsRun(b, job, env.Ref, buildURL, p.CI.URL), nil
			}
			return Run{URL: q, Status: "queued"}, nil
		}
		if !errors.Is(err, errJenkinsNotFound) {
			return Run{}, err
		}
	}
	if n, err := c.findBuildByOperation(ctx, jobURL, r.ID); err == nil {
		buildURL := c.buildURL(jobURL, n)
		b, err := c.buildAt(ctx, buildURL)
		if err != nil {
			return Run{}, err
		}
		return jenkinsRun(b, job, env.Ref, buildURL, p.CI.URL), nil
	} else if !errors.Is(err, errNoMatch) {
		return Run{}, err
	}
	if item, err := c.findQueuedByOperation(ctx, jobURL, r.ID); err == nil {
		if item.Cancelled {
			return Run{}, errors.New("远端排队已取消，需要人工核对")
		}
		if item.Executable != nil && item.Executable.Number > 0 {
			buildURL := c.buildURL(jobURL, item.Executable.Number)
			b, err := c.buildAt(ctx, buildURL)
			if err != nil {
				return Run{}, err
			}
			return jenkinsRun(b, job, env.Ref, buildURL, p.CI.URL), nil
		}
		return Run{URL: item.URL, Status: "queued"}, nil
	} else if !errors.Is(err, errNoMatch) {
		return Run{}, err
	}
	return Run{}, errNoMatch
}

func (p Platform) retryJenkins(ctx context.Context, run Run) error {
	c, err := p.jenkins(ctx)
	if err != nil {
		return err
	}
	if !underBase(p.CI.URL, run.URL) {
		return errors.New("远端构建地址不属于已登记的 Jenkins")
	}
	build, err := c.buildAt(ctx, run.URL)
	if err != nil {
		return err
	}
	pipeline := strings.Contains(build.Class, "WorkflowRun") || strings.Contains(build.Class, "FlowRun")
	paths := []string{"retry"}
	if !pipeline {
		paths = append(paths, "rebuild")
	}
	var firstErr error
	for _, path := range paths {
		res, err := c.post(ctx, strings.TrimRight(run.URL, "/")+"/"+path)
		if err == nil {
			res.Body.Close()
			return nil
		}
		if firstErr == nil {
			firstErr = err
		}
	}
	return fmt.Errorf("Jenkins 重试失败（作业需支持 Pipeline retry 或 Rebuild 插件）: %w", firstErr)
}
