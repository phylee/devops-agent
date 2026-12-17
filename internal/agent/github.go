package agent

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"devops-agent/internal/httpclient"
)

func (p Platform) github(ctx context.Context, method, path string, body, out any) error {
	if !repoName.MatchString(p.Repository) {
		return errors.New("请先登记 GitHub 仓库")
	}
	return httpclient.RequestWithToken(ctx, method, "https://api.github.com/repos/"+p.Repository+path, p.GitHubToken, body, out)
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
