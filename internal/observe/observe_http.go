package observe

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"devops-agent/internal/httpclient"
)

func doJSON(ctx context.Context, method, endpoint string, headers map[string]string, body, out any) error {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, r)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := (&http.Client{Timeout: 20 * time.Second, CheckRedirect: httpclient.NoRedirect}).Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		// Proxies can echo credentials and request headers in error pages.
		return fmt.Errorf("%s %s 返回 HTTP %d", method, req.URL.Path, res.StatusCode)
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<20))
		return nil
	}
	return json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(out)
}

// Preserve legacy authentication. An explicit query tenant overrides the saved Loki header.
func (c Connection) AuthHeaders() map[string]string {
	secret := c.Token
	h := map[string]string{}

	if c.Grafana != nil && c.Grafana.OrgID > 0 {
		h["X-Grafana-Org-Id"] = strconv.Itoa(c.Grafana.OrgID)
	}
	for name, value := range c.Headers {
		h[http.CanonicalHeaderKey(name)] = value
	}
	if c.Kind == "loki" && c.Tenant != "" {
		h[http.CanonicalHeaderKey("X-Scope-OrgID")] = c.Tenant
	}
	if secret == "" {
		return h
	}
	if c.Kind != "elasticsearch" {
		h["Authorization"] = "Bearer " + secret
		return h
	}
	auth := "apikey"
	if c.Elastic != nil && c.Elastic.Auth != "" {
		auth = strings.ToLower(c.Elastic.Auth)
	}
	switch auth {
	case "none":
	case "basic":
		h["Authorization"] = "Basic " + base64.StdEncoding.EncodeToString([]byte(secret))
	case "bearer":
		h["Authorization"] = "Bearer " + secret
	default:
		h["Authorization"] = "ApiKey " + secret
	}
	return h
}

// Test 只验证连通性与凭据是否可用，不读取业务数据。
func (c Connection) Test(ctx context.Context) error {
	headers := c.AuthHeaders()
	base := strings.TrimRight(c.URL, "/")
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	switch c.Kind {
	case "grafana":
		var health struct {
			Database string `json:"database"`
			Version  string `json:"version"`
		}
		if err := doJSON(ctx, http.MethodGet, base+"/api/health", headers, nil, &health); err != nil {
			return err
		}
		if health.Database != "" && health.Database != "ok" {
			return fmt.Errorf("Grafana 数据库状态为 %s", httpclient.MaskHeaders(health.Database, headers))
		}
		if c.Token != "" || len(c.Headers) > 0 {
			now := time.Now()
			params := url.Values{"from": {strconv.FormatInt(now.Add(-time.Hour).UnixMilli(), 10)}, "to": {strconv.FormatInt(now.UnixMilli(), 10)}, "limit": {"1"}}
			if err := doJSON(ctx, http.MethodGet, base+"/api/annotations?"+params.Encode(), headers, nil, &[]any{}); err != nil {
				return fmt.Errorf("读取注解失败，请检查只读权限: %w", err)
			}
		}
		return nil
	case "elasticsearch":
		var info struct {
			Version struct {
				Number       string `json:"number"`
				Distribution string `json:"distribution"`
			} `json:"version"`
		}
		if err := doJSON(ctx, http.MethodGet, base+"/", headers, nil, &info); err != nil {
			return err
		}
		if info.Version.Number == "" {
			return errors.New("响应不像 Elasticsearch 或 OpenSearch")
		}
		return nil
	case "prometheus":
		var res struct {
			Status string `json:"status"`
		}
		if err := doJSON(ctx, http.MethodGet, base+"/api/v1/query?query=vector%281%29", headers, nil, &res); err != nil {
			return err
		}
		if res.Status != "success" {
			return errors.New("Prometheus 查询未返回 success")
		}
		return nil
	case "loki":
		_, err := labelList(ctx, base+"/loki/api/v1/labels", headers)
		return err
	default:
		return fmt.Errorf("不支持的数据源类型 %s", c.Kind)
	}
}
