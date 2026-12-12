package agent

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type PipelineConfig struct{ TriggerURL, HistoryURL, Token string }

func (e *Engine) pipelineFile(project string) string {
	return filepath.Join(e.Dir, "config", fmt.Sprintf("pipeline-%x.json", sha256.Sum256([]byte(project))))
}

func (e *Engine) Pipeline(project string) (PipelineConfig, error) {
	var c PipelineConfig
	b, err := os.ReadFile(e.pipelineFile(project))
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	err = json.Unmarshal(b, &c)
	return c, err
}

func (c PipelineConfig) validate() error {
	for _, raw := range []string{c.TriggerURL, c.HistoryURL} {
		if raw == "" {
			return errors.New("请填写触发流水线和流水线历史列表两个接口")
		}
		u, err := url.Parse(raw)
		if err != nil {
			return errors.New("流水线接口地址无效")
		}
		u.RawQuery = ""
		if err := validateEndpoint(u.String()); err != nil {
			return err
		}
	}
	return validSecret(c.Token)
}

func (e *Engine) SavePipeline(project string, c PipelineConfig) error {
	c.TriggerURL = strings.TrimSpace(c.TriggerURL)
	c.HistoryURL = strings.TrimSpace(c.HistoryURL)
	c.Token = strings.TrimSpace(c.Token)
	if err := c.validate(); err != nil {
		return err
	}
	return writePrivateJSON(e.pipelineFile(project), c)
}

func (e *Engine) pipelineRequest(project, method, branch string) ([]byte, error) {
	c, err := e.Pipeline(project)
	if err != nil {
		return nil, err
	}
	if err = c.validate(); err != nil {
		return nil, err
	}
	endpoint := c.HistoryURL
	var body io.Reader
	if method == http.MethodPost {
		endpoint = c.TriggerURL
		params := map[string]string{}
		if branch = strings.TrimSpace(branch); branch != "" {
			params["branch"] = branch
		}
		b, _ := json.Marshal(params)
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, endpoint, body)
	if err != nil {
		return nil, errors.New("流水线接口地址无效")
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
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
	if method == http.MethodPost {
		return nil, nil
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, (2<<20)+1))
	if len(b) > 2<<20 {
		return nil, errors.New("历史列表超过 2 MiB，请在接口中限制返回数量")
	}
	return b, err
}

func (e *Engine) TriggerPipeline(project, branch string) error {
	_, err := e.pipelineRequest(project, http.MethodPost, branch)
	return err
}

func (e *Engine) PipelineHistory(project string) ([]map[string]any, error) {
	b, err := e.pipelineRequest(project, http.MethodGet, "")
	if err != nil {
		return nil, err
	}
	for depth := 0; depth < 3; depth++ {
		var rows []map[string]any
		if json.Unmarshal(b, &rows) == nil && rows != nil {
			return rows, nil
		}
		var obj map[string]json.RawMessage
		if json.Unmarshal(b, &obj) != nil {
			break
		}
		for _, key := range []string{"items", "list", "data", "runs", "records"} {
			if v, ok := obj[key]; ok {
				b = v
				break
			}
		}
	}
	return nil, errors.New("流水线历史需返回 JSON 对象数组，可放在 data、items 或 list 中")
}
