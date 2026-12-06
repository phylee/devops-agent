package agent

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// GitHub returns a short-lived signed download URL for job logs. Follow it
// without forwarding the repository credential.
func (p Platform) jobLog(ctx context.Context, id int64) (string, error) {
	endpoint := fmt.Sprintf("https://api.github.com/repos/%s/actions/jobs/%d/logs", p.Repository, id)
	req, err := http.NewRequestWithContext(ctx, "GET", endpoint, nil)
	if err != nil {
		return "", err
	}
	v, err := key(ctx, p.GitHubKey)
	if err != nil {
		return "", err
	}
	if v != "" {
		req.Header.Set("Authorization", "Bearer "+v)
	}
	client := http.Client{Timeout: 15 * time.Second, CheckRedirect: noRedirect}
	res, err := client.Do(req)
	if err != nil {
		return "", err
	}
	if res.StatusCode == 302 {
		u, err := res.Location()
		res.Body.Close()
		if err != nil || u.Scheme != "https" || u.User != nil {
			return "", fmt.Errorf("日志地址无效")
		}
		req, err = http.NewRequestWithContext(ctx, "GET", u.String(), nil)
		if err != nil {
			return "", err
		}
		res, err = client.Do(req)
		if err != nil {
			return "", fmt.Errorf("下载 job %d 日志失败", id)
		}
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return "", fmt.Errorf("日志 HTTP %d", res.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, (1<<20)+1))
	return boundedLog(b), err
}
func (p Platform) jobError(ctx context.Context, id int64) (string, error) {
	text, err := p.jobLog(ctx, id)
	if err != nil {
		return "", err
	}
	scan := bufio.NewScanner(strings.NewReader(text))
	scan.Buffer(make([]byte, 4096), 1<<20)
	for scan.Scan() {
		s := scan.Text()
		lower := strings.ToLower(s)
		for _, marker := range []string{"##[error]", "--- fail:", "assertionerror", "fatal error:", "permission denied", "failed to connect", "timed out"} {
			if strings.Contains(lower, marker) {
				return s[:min(len(s), 1024)], nil
			}
		}
	}
	return "", scan.Err()
}

func classifyCI(s string) string {
	l := strings.ToLower(s)
	switch {
	case strings.Contains(l, "permission denied"), strings.Contains(l, "unauthorized"):
		return "权限错误"
	case strings.Contains(l, "timed out"), strings.Contains(l, "failed to connect"), strings.Contains(l, "connection refused"), strings.Contains(l, "no such host"), strings.Contains(l, "temporarily unavailable"):
		return "疑似基础设施故障"
	case strings.Contains(l, "assertionerror"), strings.Contains(l, "--- fail:"), strings.Contains(l, "npm err!"), strings.Contains(l, "error ts"), strings.Contains(l, "compilation error"):
		return "测试失败"
	default:
		return "原因待确认"
	}
}

func (e *Engine) RetryCI(project, input, sha string) error {
	p, err := e.Platform(project)
	if err != nil {
		return err
	}
	ctx, c := context.WithTimeout(context.Background(), time.Minute)
	defer c()
	ci, err := p.inspectCI(ctx, input)
	if err != nil {
		return err
	}
	if !ci.Current || ci.Run.SHA != sha || ci.Run.Conclusion != "failure" || !strings.Contains(strings.Join(ci.Failures, "\n"), "疑似基础设施故障") {
		return fmt.Errorf("仅可重试最新提交上疑似基础设施故障的失败运行")
	}
	allowed := false
	for _, env := range p.Environments {
		if p.ciProvider() == "jenkins" {
			if ci.Run.Path == p.CI.buildJobPath(env) && (ci.Run.Branch == "" || ci.Run.Branch == env.Ref) {
				allowed = true
			}
		} else if ci.Run.Path == ".github/workflows/"+env.BuildWorkflow && ci.Run.Branch == env.Ref {
			allowed = true
		}
	}
	if !allowed {
		return fmt.Errorf("该运行未绑定到受信任的构建流程")
	}
	provider := p.ciProvider()
	id := fmt.Sprintf("%s/%s/%d/%s", provider, p.Repository+"|"+p.CI.URL, ci.Run.ID, sha)
	res, err := e.db.Exec(`INSERT OR IGNORE INTO objects(kind,id,data) VALUES('ci-retry',?,'{}')`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("该运行的重试请求已登记，请核对远端记录")
	}
	if provider == "jenkins" {
		return p.retryJenkins(ctx, ci.Run)
	}
	return p.github(ctx, "POST", fmt.Sprintf("/actions/runs/%d/rerun-failed-jobs", ci.Run.ID), nil, nil)
}
