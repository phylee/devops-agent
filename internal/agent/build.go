package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"devops-agent/internal/credential"
)

// BuildSource is a navigation hint, never an authorization or proof of success.
type BuildSource struct {
	URL, Branch, SHA string
}

func (p Platform) checkBuildSource(s BuildSource) error {
	invalid := errors.New("来源构建与项目 CI 不匹配，请检查连接或移除关联")
	if len(s.URL) > 4096 || len(s.Branch) > 1024 || len(s.SHA) > 128 || strings.ContainsAny(s.Branch+s.SHA, "\r\n\x00") {
		return invalid
	}
	if p.ciProvider() == "jenkins" {
		c, ref, err := p.jenkinsRef(context.Background(), s.URL)
		if err != nil || !validJobPath(p.CI.Job) {
			return invalid
		}
		job := p.CI.Job
		if p.CI.Multibranch {
			child, ok := strings.CutPrefix(ref.JobPath, job+"/")
			if !ok || child == "" || strings.Contains(child, "/") || child == "." || child == ".." {
				return invalid
			}
			job = ref.JobPath
		}
		if strings.TrimSuffix(s.URL, "/") != strings.TrimSuffix(c.buildURL(c.jobURL(job), ref.Number), "/") {
			return invalid
		}
		return nil
	}
	id, err := parseRun(p.Repository, s.URL)
	if err != nil || p.Repository == "" || s.URL != fmt.Sprintf("https://github.com/%s/actions/runs/%d", p.Repository, id) {
		return invalid
	}
	return nil
}

// TriggerBuild delegates execution to the saved CI platform; scripts stay there.
func (e *Engine) TriggerBuild(project, ref string, inputs map[string]string) (string, error) {
	p, err := e.Platform(project)
	if err != nil {
		return "", err
	}
	return p.triggerBuild(ref, inputs)
}
func (p Platform) triggerBuild(ref string, inputs map[string]string) (string, error) {
	if inputs == nil {
		inputs = map[string]string{}
	}
	ref = strings.TrimSpace(ref)
	if ref == "" {
		ref = p.CI.Ref
	}
	if len(inputs) > 50 {
		return "", errors.New("构建参数最多 50 项")
	}
	for k, v := range inputs {
		if !labelValue.MatchString(k) || len(v) > 8192 {
			return "", errors.New("构建参数名称或长度无效")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if p.ciProvider() == "jenkins" {
		c, err := p.jenkins()
		if err != nil {
			return "", err
		}
		if !validJobPath(p.CI.Job) {
			return "", errors.New("请配置完整 Jenkins 作业路径")
		}
		job := p.CI.Job
		if p.CI.Multibranch {
			if ref == "" || ref == "." || ref == ".." || strings.ContainsAny(ref, "\x00\r\n") {
				return "", errors.New("请输入有效分支名")
			}
			// Jenkins encodes slash-containing branch names before URL escaping.
			job += "/" + url.PathEscape(ref)
		} else if ref != "" && p.CI.BranchParam == "" {
			return "", errors.New("请在 CI 连接中配置普通 Job 的分支参数名，或启用多分支 Pipeline")
		}
		params := url.Values{}
		for k, v := range inputs {
			params.Set(k, v)
		}
		if !p.CI.Multibranch && p.CI.BranchParam != "" && ref != "" {
			params.Set(p.CI.BranchParam, ref)
		}
		if len(params) > 0 {
			return c.postBuild(ctx, job, params)
		}
		res, err := c.post(ctx, c.jobURL(job)+"/build")
		if err != nil {
			return "", err
		}
		defer res.Body.Close()
		return c.resolve(res.Header.Get("Location")), nil
	}
	if !repoName.MatchString(p.Repository) || !workflowName.MatchString(p.CI.Workflow) || ref == "" {
		return "", errors.New("请配置 GitHub 仓库、工作流文件名和分支或 Tag")
	}
	err := p.github(ctx, "POST", "/actions/workflows/"+url.PathEscape(p.CI.Workflow)+"/dispatches", map[string]any{"ref": ref, "inputs": inputs}, nil)
	if err != nil {
		return "", err
	}
	return "https://github.com/" + p.Repository + "/actions/workflows/" + url.PathEscape(p.CI.Workflow), nil
}

func (e *Engine) BuildRuns(project string) ([]Run, error) {
	p, err := e.Platform(project)
	if err != nil {
		return nil, err
	}
	return p.buildRuns()
}
func (p Platform) buildRuns() ([]Run, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if p.ciProvider() == "jenkins" {
		c, err := p.jenkins()
		if err != nil {
			return nil, err
		}
		if !validJobPath(p.CI.Job) {
			return nil, errors.New("请配置 Jenkins 作业路径")
		}
		tree := "builds[number,queueId,url,result,building,displayName,timestamp,duration,actions[parameters[name,value],causes[userName],lastBuiltRevision[SHA1,branch[name]]]]{0,20}"
		var data struct {
			Builds []jenkinsBuild
			Jobs   []struct {
				Name   string
				Builds []jenkinsBuild
			}
		}
		if p.CI.Multibranch {
			tree = "jobs[name," + tree + "]"
		}
		if err := c.getJSON(ctx, c.jobURL(p.CI.Job)+"/api/json?tree="+url.QueryEscape(tree), &data); err != nil {
			return nil, err
		}
		runs := []Run{}
		appendBuilds := func(builds []jenkinsBuild, job, branch string) {
			for _, b := range builds {
				branchName := branch
				if branchName == "" {
					branchName = p.jenkinsBranch(b, jenkinsRef{})
				}
				r := c.historyRun(b, job, branchName)
				runs = append(runs, r)
			}
		}
		if p.CI.Multibranch {
			for _, j := range data.Jobs {
				branch, err := url.PathUnescape(j.Name)
				if err != nil {
					branch = j.Name
				}
				appendBuilds(j.Builds, p.CI.Job+"/"+j.Name, branch)
			}
		} else {
			appendBuilds(data.Builds, p.CI.Job, "")
		}
		return newestBuildRuns(runs), nil
	}
	if !repoName.MatchString(p.Repository) {
		return nil, errors.New("请配置 GitHub 仓库")
	}
	path := "/actions/runs?per_page=20"
	if p.CI.Workflow != "" {
		path = "/actions/workflows/" + url.PathEscape(p.CI.Workflow) + "/runs?per_page=20"
	}
	var data struct {
		Runs []Run `json:"workflow_runs"`
	}
	err := p.github(ctx, "GET", path, nil, &data)
	return newestBuildRuns(data.Runs), err
}

// Sort by start time so a long-running old build cannot jump above newer builds.
func newestBuildRuns(runs []Run) []Run {
	sort.SliceStable(runs, func(i, j int) bool {
		timestamp := func(r Run) time.Time {
			value := r.CreatedAt
			if value == "" {
				value = r.UpdatedAt
			}
			t, _ := time.Parse(time.RFC3339Nano, value)
			return t
		}
		a, b := timestamp(runs[i]), timestamp(runs[j])
		if a.Equal(b) {
			return runs[i].ID > runs[j].ID
		}
		return a.After(b)
	})
	if len(runs) > 20 {
		runs = runs[:20]
	}
	return runs
}

type BuildLog struct{ Name, Text, Problem string }

func (e *Engine) BuildLogs(project, input string) ([]BuildLog, error) {
	p, err := e.Platform(project)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if p.ciProvider() == "jenkins" {
		c, r, err := p.jenkinsRef(ctx, input)
		if err != nil {
			return nil, err
		}
		res, err := c.do(ctx, "GET", r.BuildURL+"consoleText", nil)
		if err != nil {
			return nil, err
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("日志 HTTP %d", res.StatusCode)
		}
		b, err := io.ReadAll(io.LimitReader(res.Body, (1<<20)+1))
		if err != nil {
			return nil, err
		}
		return []BuildLog{{Name: "Console", Text: boundedLog(b)}}, nil
	}
	id, err := parseRun(p.Repository, input)
	if err != nil {
		return nil, err
	}
	var data struct {
		Jobs []struct {
			ID   int64
			Name string
		}
		Total int `json:"total_count"`
	}
	if err = p.github(ctx, "GET", fmt.Sprintf("/actions/runs/%d/jobs?per_page=20", id), nil, &data); err != nil {
		return nil, err
	}
	out := []BuildLog{}
	for _, j := range data.Jobs {
		s, err := p.jobLog(ctx, j.ID)
		v := BuildLog{Name: j.Name, Text: s}
		if err != nil {
			v.Problem = credential.Redact(err.Error())
		}
		out = append(out, v)
	}
	if data.Total > 20 {
		out = append(out, BuildLog{Name: "提示", Text: "仅展示前 20 个作业，请到 CI 平台查看其余日志。"})
	}
	return out, nil
}
func boundedLog(b []byte) string {
	if len(b) > 1<<20 {
		return credential.Redact(string(b[:1<<20])) + "\n…日志超过 1 MiB，剩余内容请到 CI 平台查看。"
	}
	return credential.Redact(string(b))
}
