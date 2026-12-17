package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"devops-agent/internal/credential"
	"devops-agent/internal/httpclient"
)

func (p Platform) jenkins() (*jenkinsClient, error) {
	base := strings.TrimRight(strings.TrimSpace(p.CI.URL), "/")
	if base == "" {
		return nil, errors.New("请先登记 Jenkins 地址")
	}
	if err := httpclient.ValidateEndpoint(base); err != nil {
		return nil, err
	}
	return &jenkinsClient{base: base, user: p.CI.User, token: p.CI.Token}, nil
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
	return (&http.Client{Timeout: 25 * time.Second, CheckRedirect: httpclient.NoRedirect}).Do(req)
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
		if msg := strings.TrimSpace(credential.Redact(string(b))); msg != "" {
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

func (p Platform) retryJenkins(ctx context.Context, run Run) error {
	c, err := p.jenkins()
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
