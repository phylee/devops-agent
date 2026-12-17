package agent

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"devops-agent/internal/credential"
)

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
				s = strings.TrimSpace(credential.Redact(s))
				if s != "" {
					return s[:min(len(s), 1024)], nil
				}
			}
		}
	}
	return "", scan.Err()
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
