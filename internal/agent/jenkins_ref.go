package agent

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
)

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
	c, err := p.jenkins()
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
