package pipeline

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"devops-agent/internal/credential"
	"devops-agent/internal/httpclient"
)

type PipelineConfig struct {
	WebhookOnly                                                               bool
	HistoryHeaders                                                            string
	inputs                                                                    map[string]string
	TriggerURL, HistoryURL, Token                                             string
	Headers, Body, SuccessPath, SuccessValue, ListPath, StatusPath, StatusMap string
}

func (e *Catalog) PipelineFile(project string) string {
	return filepath.Join(e.dir, "config", fmt.Sprintf("pipeline-%x.json", sha256.Sum256([]byte(project))))
}

func (c PipelineConfig) validate() error {
	urls := []string{c.TriggerURL}
	if !c.WebhookOnly {
		urls = append(urls, c.HistoryURL)
	}
	for _, raw := range urls {
		if raw == "" {
			return errors.New("请填写所选模式需要的接口地址")
		}
		u, err := url.Parse(raw)
		if err != nil {
			return errors.New("流水线接口地址无效")
		}
		u.RawQuery = ""
		if err := httpclient.ValidateEndpoint(u.String()); err != nil {
			return err
		}
	}
	if err := credential.ValidSecret(c.Token); err != nil {
		return err
	}
	if (c.SuccessPath == "") != (c.SuccessValue == "") {
		return errors.New("触发成功字段和值需同时填写")
	}
	if _, err := c.headers(false); err != nil {
		return err
	}
	if _, err := c.headers(true); err != nil {
		return err
	}
	if _, err := c.payload(""); err != nil {
		return err
	}
	_, err := parseMap(c.StatusMap)
	return err
}

func (c *PipelineConfig) trim() {
	c.TriggerURL = strings.TrimSpace(c.TriggerURL)
	c.HistoryURL = strings.TrimSpace(c.HistoryURL)
	c.Token = strings.TrimSpace(c.Token)
}
func (c PipelineConfig) request(method, branch string) ([]byte, error) {
	if err := c.validate(); err != nil {
		return nil, err
	}
	endpoint := c.HistoryURL
	var body io.Reader
	if method == http.MethodPost {
		endpoint = c.TriggerURL
		b, err := c.payload(strings.TrimSpace(branch))
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, endpoint, body)
	if err != nil {
		return nil, errors.New("流水线接口地址无效")
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	headers, err := c.headers(method == http.MethodGet)
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	client := http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return nil, errors.New("流水线请求失败，请检查网络、证书和接口地址")
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, fmt.Errorf("流水线接口返回 HTTP %d", res.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, (2<<20)+1))
	if err != nil {
		return nil, errors.New("读取流水线响应失败")
	}
	if len(b) > 2<<20 {
		return nil, errors.New("流水线响应超过 2 MiB")
	}
	var data any
	parsed := json.Unmarshal(b, &data) == nil
	if method == http.MethodPost && c.SuccessPath != "" {
		v := pipelineField(data, c.SuccessPath)
		if v == nil || fmt.Sprint(v) != c.SuccessValue {
			return nil, errors.New("触发结果与配置的成功条件不符")
		}
	} else {
		if obj, ok := data.(map[string]any); ok {
			success := strings.ToLower(fmt.Sprint(obj["success"]))
			code := fmt.Sprint(obj["code"])
			n, err := strconv.Atoi(code)
			if success == "false" || success == "0" || err == nil && (n < 0 || n >= 400) || strings.EqualFold(code, "error") || strings.EqualFold(code, "failed") {
				return nil, errors.New("流水线接口返回业务失败，请检查服务端记录或成功条件")
			}
		}
		if method == http.MethodPost && !parsed {
			t := strings.TrimSpace(string(b))
			if strings.HasPrefix(t, "<") || strings.Contains(res.Header.Get("Content-Type"), "json") && t != "" {
				return nil, errors.New("触发响应不是有效 JSON，请检查接口或登录状态")
			}
		}
	}
	return b, nil
}

func (c PipelineConfig) history() ([]map[string]any, error) {
	if c.WebhookOnly {
		return nil, errors.New("Webhook 未配置历史查询")
	}
	b, err := c.request(http.MethodGet, "")
	if err != nil {
		return nil, err
	}
	var data any
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if !json.Valid(b) || dec.Decode(&data) != nil {
		return nil, errors.New("历史接口未返回有效 JSON")
	}
	if c.ListPath != "" {
		data = pipelineField(data, c.ListPath)
	} else {
		for depth := 0; depth < 2; depth++ {
			obj, ok := data.(map[string]any)
			if !ok {
				break
			}
			for _, k := range []string{"items", "list", "data", "runs", "records"} {
				if v, ok := obj[k]; ok {
					data = v
					break
				}
			}
		}
	}
	rows, ok := data.([]any)
	if !ok {
		return nil, errors.New("未找到流水线历史数组，请检查列表路径")
	}
	mapping, _ := parseMap(c.StatusMap)
	result := make([]map[string]any, 0, len(rows))
	for _, item := range rows {
		row, ok := item.(map[string]any)
		if !ok {
			return nil, errors.New("历史数组中包含无效记录")
		}
		paths := []string{"status", "state", "result"}
		if c.StatusPath != "" {
			paths = []string{c.StatusPath}
		}
		for _, path := range paths {
			if v := pipelineField(row, path); v != nil {
				status := fmt.Sprint(v)
				if mapped, ok := mapping[status]; ok {
					status = mapped
				}
				row["status"] = status
				break
			}
		}
		result = append(result, row)
	}
	return result, nil
}

func pipelineField(data any, path string) any {
	for _, part := range strings.Split(path, ".") {
		obj, ok := data.(map[string]any)
		if !ok {
			return nil
		}
		data = obj[part]
	}
	return data
}
func parseMap(s string) (map[string]string, error) {
	m := map[string]string{}
	if s != "" && (json.Unmarshal([]byte(s), &m) != nil || m == nil) {
		return nil, errors.New("请求头和状态映射需为 JSON 字符串键值对")
	}
	return m, nil
}

// An explicit history override replaces all shared credentials, including legacy tokens.
func (c PipelineConfig) headers(history bool) (map[string]string, error) {
	raw, token := c.Headers, c.Token
	if history && c.HistoryHeaders != "" {
		raw, token = c.HistoryHeaders, ""
	}
	h, err := parseMap(raw)
	if err != nil {
		return nil, err
	}
	if err = httpclient.ValidateHeaders(h, token); err != nil {
		return nil, err
	}
	if token != "" {
		h["Authorization"] = "Bearer " + token
	}
	return h, nil
}
func (c PipelineConfig) payload(branch string) ([]byte, error) {
	if c.Body == "" {
		params := map[string]string{}
		for k, v := range c.inputs {
			params[k] = v
		}
		if branch != "" {
			params["branch"] = branch
		}
		return json.Marshal(params)
	}
	quoted, _ := json.Marshal(branch)
	pairs := []string{"{{branch}}", string(quoted[1 : len(quoted)-1])}
	for k, v := range c.inputs {
		q, _ := json.Marshal(v)
		pairs = append(pairs, "{{"+k+"}}", string(q[1:len(q)-1]))
	}
	b := []byte(strings.NewReplacer(pairs...).Replace(c.Body))
	var obj map[string]json.RawMessage
	if json.Unmarshal(b, &obj) != nil || obj == nil {
		return nil, errors.New("触发模板需为 JSON 对象，分支占位符放在字符串内")
	}
	return b, nil
}
