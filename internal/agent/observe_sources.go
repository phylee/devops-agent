package agent

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	queryTimeout      = 15 * time.Second
	evidenceTextLimit = 16 << 10
	logLineLimit      = 100
)

// LogLine 是适配器归一化后的一条日志，字段名按各数据源常见约定提取。
type LogLine struct {
	At, Level, Line string
}

type LogResult struct {
	Lines     []LogLine
	Total     int
	Truncated bool
}

type metricSample struct {
	Labels map[string]string
	Value  float64
}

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
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := (&http.Client{Timeout: 20 * time.Second, CheckRedirect: noRedirect}).Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		snippet, _ := io.ReadAll(io.LimitReader(res.Body, 512))
		return fmt.Errorf("%s %s 返回 HTTP %d: %s", method, req.URL.Path, res.StatusCode, redact(strings.TrimSpace(string(snippet))))
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<20))
		return nil
	}
	return json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(out)
}

func doStatus(ctx context.Context, method, endpoint string, headers map[string]string) error {
	req, err := http.NewRequestWithContext(ctx, method, endpoint, nil)
	if err != nil {
		return err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := (&http.Client{Timeout: 20 * time.Second, CheckRedirect: noRedirect}).Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<20))
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return fmt.Errorf("%s %s 返回 HTTP %d", method, req.URL.Path, res.StatusCode)
	}
	return nil
}

func (c Connection) authHeaders(ctx context.Context) (map[string]string, error) {
	secret, err := key(ctx, c.KeyRef)
	if err != nil {
		return nil, err
	}
	h := map[string]string{}
	if c.Grafana != nil && c.Grafana.OrgID > 0 {
		h["X-Grafana-Org-Id"] = strconv.Itoa(c.Grafana.OrgID)
	}
	if secret == "" {
		return h, nil
	}
	if c.Kind != "elasticsearch" {
		h["Authorization"] = "Bearer " + secret
		return h, nil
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
	return h, nil
}

// Test 只验证连通性与凭据是否可用，不读取业务数据。
func (c Connection) Test(ctx context.Context) error {
	headers, err := c.authHeaders(ctx)
	if err != nil {
		return err
	}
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
			return fmt.Errorf("Grafana 数据库状态为 %s", health.Database)
		}
		if c.KeyRef != "" {
			now := time.Now()
			params := url.Values{"from": {strconv.FormatInt(now.Add(-time.Hour).UnixMilli(), 10)}, "to": {strconv.FormatInt(now.UnixMilli(), 10)}, "limit": {"1"}}
			if err := doJSON(ctx, http.MethodGet, base+"/api/annotations?"+params.Encode(), headers, nil, &[]any{}); err != nil {
				return fmt.Errorf("读取注解失败，请检查只读 token 权限: %w", err)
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
		return doStatus(ctx, http.MethodGet, base+"/ready", headers)
	default:
		return fmt.Errorf("不支持的数据源类型 %s", c.Kind)
	}
}

func (c Connection) grafanaDatasource(uid string) (GrafanaDatasource, error) {
	if c.Grafana == nil || len(c.Grafana.Datasources) == 0 {
		return GrafanaDatasource{}, errors.New("Grafana 连接未登记数据源")
	}
	if uid == "" {
		if len(c.Grafana.Datasources) == 1 {
			return c.Grafana.Datasources[0], nil
		}
		return GrafanaDatasource{}, errors.New("请指定 Grafana Datasource UID")
	}
	for _, ds := range c.Grafana.Datasources {
		if ds.UID == uid {
			return ds, nil
		}
	}
	return GrafanaDatasource{}, fmt.Errorf("Grafana 数据源未登记: %s", uid)
}

type grafanaField struct {
	Name   string            `json:"name"`
	Type   string            `json:"type"`
	Labels map[string]string `json:"labels"`
}

type grafanaFrame struct {
	Schema struct {
		Fields []grafanaField `json:"fields"`
	} `json:"schema"`
	Data struct {
		Values [][]json.RawMessage `json:"values"`
	} `json:"data"`
}

type grafanaResult struct {
	Error  string         `json:"error"`
	Frames []grafanaFrame `json:"frames"`
}

func (c Connection) grafanaQuery(ctx context.Context, ds GrafanaDatasource, expr string, from, to time.Time, instant bool, maxPoints int) ([]grafanaFrame, error) {
	if ds.Type == "" {
		return nil, fmt.Errorf("数据源 %s 缺少类型", ds.UID)
	}
	headers, err := c.authHeaders(ctx)
	if err != nil {
		return nil, err
	}
	if maxPoints < 1 {
		maxPoints = 1
	}
	query := map[string]any{
		"refId":         "A",
		"datasource":    map[string]string{"type": ds.Type, "uid": ds.UID},
		"expr":          expr,
		"instant":       instant,
		"range":         !instant,
		"intervalMs":    1000,
		"maxDataPoints": maxPoints,
	}
	if ds.Type == "loki" && !instant {
		query["queryType"] = "range"
	}
	body := map[string]any{
		"from":    strconv.FormatInt(from.UnixMilli(), 10),
		"to":      strconv.FormatInt(to.UnixMilli(), 10),
		"queries": []any{query},
	}
	var res struct {
		Results map[string]grafanaResult `json:"results"`
	}
	if err = doJSON(ctx, http.MethodPost, strings.TrimRight(c.URL, "/")+"/api/ds/query", headers, body, &res); err != nil {
		return nil, err
	}
	if len(res.Results) == 0 {
		return nil, errors.New("Grafana 未返回查询结果")
	}
	out := []grafanaFrame{}
	for _, r := range res.Results {
		if r.Error != "" {
			return nil, errors.New(r.Error)
		}
		out = append(out, r.Frames...)
	}
	return out, nil
}

func grafanaMetricSamples(frames []grafanaFrame) []metricSample {
	out := []metricSample{}
	for _, f := range frames {
		for i, field := range f.Schema.Fields {
			if field.Type != "number" && !strings.EqualFold(field.Name, "Value") {
				continue
			}
			if i >= len(f.Data.Values) {
				continue
			}
			for _, raw := range f.Data.Values[i] {
				if string(raw) == "null" {
					continue
				}
				var v float64
				if err := json.Unmarshal(raw, &v); err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
					continue
				}
				out = append(out, metricSample{Labels: field.Labels, Value: v})
			}
		}
	}
	return out
}

func (c Connection) grafanaLogs(ctx context.Context, check Check, env Environment, from, to time.Time) (LogResult, error) {
	ds, err := c.grafanaDatasource(check.Datasource)
	if err != nil {
		return LogResult{}, err
	}
	frames, err := c.grafanaQuery(ctx, ds, expandCheckQuery(check.Query, env, from, to), from, to, false, logLineLimit)
	if err != nil {
		return LogResult{}, err
	}
	lines := []LogLine{}
	for _, f := range frames {
		timeIdx, textIdx := -1, -1
		for i, field := range f.Schema.Fields {
			if field.Type == "time" || strings.EqualFold(field.Name, "Time") {
				timeIdx = i
			}
		}
		preferred := []string{"Line", "line", "log", "message", "msg", "body"}
		for _, name := range preferred {
			for i, field := range f.Schema.Fields {
				if field.Type == "string" && strings.EqualFold(field.Name, name) {
					textIdx = i
					break
				}
			}
			if textIdx >= 0 {
				break
			}
		}
		if textIdx < 0 {
			for i, field := range f.Schema.Fields {
				if field.Type == "string" {
					textIdx = i
					break
				}
			}
		}
		if textIdx < 0 || textIdx >= len(f.Data.Values) {
			continue
		}
		rows := len(f.Data.Values[textIdx])
		for row := 0; row < rows; row++ {
			var line string
			if err := json.Unmarshal(f.Data.Values[textIdx][row], &line); err != nil {
				continue
			}
			l := LogLine{Line: line}
			if timeIdx >= 0 && timeIdx < len(f.Data.Values) && row < len(f.Data.Values[timeIdx]) {
				l.At = grafanaTime(f.Data.Values[timeIdx][row])
			}
			if textIdx < len(f.Schema.Fields) {
				l.Level = f.Schema.Fields[textIdx].Labels["level"]
				if l.Level == "" {
					l.Level = f.Schema.Fields[textIdx].Labels["detected_level"]
				}
			}
			lines = append(lines, l)
		}
	}
	return LogResult{Lines: lines, Total: len(lines), Truncated: len(lines) >= logLineLimit}, nil
}

func grafanaTime(raw json.RawMessage) string {
	var ms float64
	if err := json.Unmarshal(raw, &ms); err == nil {
		return time.UnixMilli(int64(ms)).UTC().Format(time.RFC3339Nano)
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	return ""
}

func (c Connection) grafanaAnnotations(ctx context.Context, from, to time.Time) ([]ChangeEvent, error) {
	headers, err := c.authHeaders(ctx)
	if err != nil {
		return nil, err
	}
	params := url.Values{
		"from":  {strconv.FormatInt(from.UnixMilli(), 10)},
		"to":    {strconv.FormatInt(to.UnixMilli(), 10)},
		"limit": {"100"},
	}
	var out []struct {
		Time         int64    `json:"time"`
		Text         string   `json:"text"`
		Tags         []string `json:"tags"`
		DashboardUID string   `json:"dashboardUID"`
		PanelID      int64    `json:"panelId"`
	}
	if err = doJSON(ctx, http.MethodGet, strings.TrimRight(c.URL, "/")+"/api/annotations?"+params.Encode(), headers, nil, &out); err != nil {
		return nil, err
	}
	events := []ChangeEvent{}
	for _, a := range out {
		if a.Time <= 0 {
			continue
		}
		title := strings.TrimSpace(a.Text)
		if len([]rune(title)) > 300 {
			title = string([]rune(title)[:300])
		}
		events = append(events, ChangeEvent{
			At: time.UnixMilli(a.Time).UTC().Format(time.RFC3339), Kind: "annotation",
			Title: title, Ref: strings.Join(a.Tags, ","), Source: "grafana",
		})
	}
	return events, nil
}

func (c Connection) promMetric(ctx context.Context, expr string, at time.Time) ([]metricSample, error) {
	headers, err := c.authHeaders(ctx)
	if err != nil {
		return nil, err
	}
	params := url.Values{"query": {expr}, "time": {strconv.FormatInt(at.Unix(), 10)}}
	var res struct {
		Status string `json:"status"`
		Error  string `json:"error"`
		Data   struct {
			Result []struct {
				Metric map[string]string `json:"metric"`
				Value  []json.RawMessage `json:"value"`
			} `json:"result"`
		} `json:"data"`
	}
	if err = doJSON(ctx, http.MethodGet, strings.TrimRight(c.URL, "/")+"/api/v1/query?"+params.Encode(), headers, nil, &res); err != nil {
		return nil, err
	}
	if res.Status != "success" {
		if res.Error != "" {
			return nil, errors.New(res.Error)
		}
		return nil, errors.New("Prometheus 查询未返回 success")
	}
	out := []metricSample{}
	for _, r := range res.Data.Result {
		if len(r.Value) != 2 {
			continue
		}
		var raw string
		if err := json.Unmarshal(r.Value[1], &raw); err != nil {
			continue
		}
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			continue
		}
		out = append(out, metricSample{Labels: r.Metric, Value: v})
	}
	return out, nil
}

func (c Connection) lokiLogs(ctx context.Context, check Check, env Environment, from, to time.Time) (LogResult, error) {
	headers, err := c.authHeaders(ctx)
	if err != nil {
		return LogResult{}, err
	}
	params := url.Values{
		"query":     {expandCheckQuery(check.Query, env, from, to)},
		"start":     {strconv.FormatInt(from.UnixNano(), 10)},
		"end":       {strconv.FormatInt(to.UnixNano(), 10)},
		"limit":     {strconv.Itoa(logLineLimit)},
		"direction": {"backward"},
	}
	var res struct {
		Data struct {
			Result []struct {
				Stream map[string]string `json:"stream"`
				Values [][]string        `json:"values"`
			} `json:"result"`
		} `json:"data"`
	}
	if err = doJSON(ctx, http.MethodGet, strings.TrimRight(c.URL, "/")+"/loki/api/v1/query_range?"+params.Encode(), headers, nil, &res); err != nil {
		return LogResult{}, err
	}
	lines := []LogLine{}
	for _, stream := range res.Data.Result {
		for _, row := range stream.Values {
			if len(row) < 2 {
				continue
			}
			ns, _ := strconv.ParseInt(row[0], 10, 64)
			lines = append(lines, LogLine{At: time.Unix(0, ns).UTC().Format(time.RFC3339Nano), Level: stream.Stream["level"], Line: row[1]})
			if len(lines) >= logLineLimit {
				break
			}
		}
		if len(lines) >= logLineLimit {
			break
		}
	}
	return LogResult{Lines: lines, Total: len(lines), Truncated: len(lines) >= logLineLimit}, nil
}

func (c Connection) esLogs(ctx context.Context, check Check, env Environment, from, to time.Time) (LogResult, error) {
	if c.Elastic == nil || strings.TrimSpace(c.Elastic.Index) == "" {
		return LogResult{}, errors.New("Elasticsearch 连接未配置索引")
	}
	user, err := esUserQuery(check.Query, env, from, to)
	if err != nil {
		return LogResult{}, err
	}
	timeField := c.Elastic.TimeField
	if timeField == "" {
		timeField = "@timestamp"
	}
	wrapped := esTimeFilter(timeField, user, from, to)
	headers, err := c.authHeaders(ctx)
	if err != nil {
		return LogResult{}, err
	}
	fields := c.Elastic.sourceFields()
	body := map[string]any{
		"size":             logLineLimit,
		"track_total_hits": false,
		"timeout":          "10s",
		"sort":             []any{map[string]any{timeField: map[string]string{"order": "desc"}}},
		"_source":          fields,
		"query":            wrapped,
	}
	var res struct {
		Hits struct {
			Hits []struct {
				Source map[string]any `json:"_source"`
			} `json:"hits"`
		} `json:"hits"`
	}
	if err = doJSON(ctx, http.MethodPost, strings.TrimRight(c.URL, "/")+"/"+c.Elastic.Index+"/_search", headers, body, &res); err != nil {
		return LogResult{}, err
	}
	lines := []LogLine{}
	for _, hit := range res.Hits.Hits {
		line := esLogLine(hit.Source, c.Elastic)
		if strings.TrimSpace(line.Line) == "" {
			continue
		}
		lines = append(lines, line)
	}
	total := len(lines)
	if n, err := c.esCount(ctx, wrapped, headers); err == nil {
		total = n
	}
	return LogResult{Lines: lines, Total: total, Truncated: len(res.Hits.Hits) >= logLineLimit}, nil
}

func (c Connection) esCount(ctx context.Context, query any, headers map[string]string) (int, error) {
	var res struct {
		Count int `json:"count"`
	}
	if err := doJSON(ctx, http.MethodPost, strings.TrimRight(c.URL, "/")+"/"+c.Elastic.Index+"/_count", headers, map[string]any{"query": query}, &res); err != nil {
		return 0, err
	}
	return res.Count, nil
}

func esLogLine(source map[string]any, opts *ElasticOptions) LogLine {
	l := LogLine{}
	if opts != nil {
		l.At = fieldString(source, opts.TimeField)
		l.Level = fieldString(source, opts.LevelField)
		for _, f := range opts.MessageFields {
			if v := fieldString(source, f); v != "" {
				l.Line = v
				break
			}
		}
		if l.Line == "" {
			l.Line = fieldString(source, "message")
		}
	}
	if l.Line == "" {
		if v, ok := source["message"]; ok {
			l.Line = anyString(v)
		}
	}
	if l.Line == "" {
		b, _ := json.Marshal(source)
		l.Line = string(b)
	}
	if len([]rune(l.Line)) > 4000 {
		l.Line = string([]rune(l.Line)[:4000])
	}
	return l
}

func (o *ElasticOptions) sourceFields() []string {
	fields := []string{}
	seen := map[string]bool{}
	add := func(s string) {
		if s != "" && !seen[s] {
			seen[s] = true
			fields = append(fields, s)
		}
	}
	add(o.TimeField)
	for _, f := range o.MessageFields {
		add(f)
	}
	add(o.LevelField)
	add(o.ServiceField)
	add(o.EnvironmentField)
	if len(fields) == 0 {
		return []string{"@timestamp", "message", "level", "service", "environment"}
	}
	return fields
}

func fieldString(m map[string]any, path string) string {
	if m == nil || path == "" {
		return ""
	}
	if v, ok := m[path]; ok {
		return anyString(v)
	}
	parts := strings.Split(path, ".")
	var cur any = m
	for _, p := range parts {
		mm, ok := cur.(map[string]any)
		if !ok {
			return ""
		}
		cur = mm[p]
	}
	return anyString(cur)
}

func (c Connection) Metric(ctx context.Context, check Check, env Environment, from, to time.Time) (float64, map[string]string, int, error) {
	expr := expandCheckQuery(check.Query, env, from, to)
	var samples []metricSample
	var err error
	switch c.Kind {
	case "grafana":
		ds, dsErr := c.grafanaDatasource(check.Datasource)
		if dsErr != nil {
			return 0, nil, 0, dsErr
		}
		var frames []grafanaFrame
		frames, err = c.grafanaQuery(ctx, ds, expr, from, to, true, 1)
		if err == nil {
			samples = grafanaMetricSamples(frames)
		}
	case "prometheus":
		samples, err = c.promMetric(ctx, expr, to)
	default:
		return 0, nil, 0, fmt.Errorf("检查项 %s 的连接 %s 不支持指标查询", check.ID, c.Kind)
	}
	if err != nil {
		return 0, nil, 0, err
	}
	if len(samples) == 0 {
		return 0, nil, 0, nil
	}
	value, labels, err := reduceSamples(samples, check.Reduce)
	return value, labels, len(samples), err
}

func reduceSamples(samples []metricSample, reduce string) (float64, map[string]string, error) {
	if len(samples) == 1 {
		return samples[0].Value, samples[0].Labels, nil
	}
	switch strings.ToLower(strings.TrimSpace(reduce)) {
	case "sum":
		sum := 0.0
		for _, s := range samples {
			sum += s.Value
		}
		return sum, nil, nil
	case "avg":
		sum := 0.0
		for _, s := range samples {
			sum += s.Value
		}
		return sum / float64(len(samples)), nil, nil
	case "max":
		v := samples[0].Value
		for _, s := range samples[1:] {
			if s.Value > v {
				v = s.Value
			}
		}
		return v, nil, nil
	case "min":
		v := samples[0].Value
		for _, s := range samples[1:] {
			if s.Value < v {
				v = s.Value
			}
		}
		return v, nil, nil
	case "last":
		return samples[len(samples)-1].Value, samples[len(samples)-1].Labels, nil
	default:
		return 0, nil, fmt.Errorf("查询返回 %d 个样本，请设置 Reduce（sum/avg/max/min/last）", len(samples))
	}
}

func (c Connection) Logs(ctx context.Context, check Check, env Environment, from, to time.Time) (LogResult, error) {
	switch c.Kind {
	case "grafana":
		return c.grafanaLogs(ctx, check, env, from, to)
	case "elasticsearch":
		return c.esLogs(ctx, check, env, from, to)
	case "loki":
		return c.lokiLogs(ctx, check, env, from, to)
	default:
		return LogResult{}, fmt.Errorf("检查项 %s 的连接 %s 不支持日志查询", check.ID, c.Kind)
	}
}

func (c Connection) Changes(ctx context.Context, from, to time.Time) ([]ChangeEvent, error) {
	if c.Kind != "grafana" {
		return nil, nil
	}
	return c.grafanaAnnotations(ctx, from, to)
}

func expandCheckQuery(query string, env Environment, from, to time.Time) string {
	return strings.NewReplacer(
		"$service", env.Service,
		"$environment", env.Name,
		"$window", fmt.Sprintf("%dm", env.WindowMinutes),
		"$from", from.UTC().Format(time.RFC3339),
		"$to", to.UTC().Format(time.RFC3339),
		"$labels", labelsClause(env),
	).Replace(query)
}

func expandCheckQueryJSON(query string, env Environment, from, to time.Time) string {
	return strings.NewReplacer(
		"$service", jsonEscape(env.Service),
		"$environment", jsonEscape(env.Name),
		"$window", fmt.Sprintf("%dm", env.WindowMinutes),
		"$from", from.UTC().Format(time.RFC3339),
		"$to", to.UTC().Format(time.RFC3339),
		"$labels", jsonEscape(labelsClause(env)),
	).Replace(query)
}

func labelsClause(env Environment) string {
	if len(env.Labels) == 0 {
		return ""
	}
	keys := make([]string, 0, len(env.Labels))
	for k := range env.Labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf(`%s="%s"`, k, env.Labels[k]))
	}
	return strings.Join(parts, ",")
}

func jsonEscape(s string) string {
	b, _ := json.Marshal(s)
	if len(b) < 2 {
		return ""
	}
	return string(b[1 : len(b)-1])
}

func esUserQuery(query string, env Environment, from, to time.Time) (any, error) {
	raw := strings.TrimSpace(expandCheckQueryJSON(query, env, from, to))
	if raw == "" {
		return nil, nil
	}
	var v any
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return nil, fmt.Errorf("Elasticsearch 查询不是有效 JSON: %w", err)
	}
	if _, ok := v.(map[string]any); !ok {
		return nil, errors.New("Elasticsearch 查询应为 JSON 对象")
	}
	if err := forbidESKeys(v); err != nil {
		return nil, err
	}
	return v, nil
}

func forbidESKeys(v any) error {
	switch x := v.(type) {
	case map[string]any:
		for k, child := range x {
			switch strings.ToLower(k) {
			case "script", "script_fields", "runtime_mappings", "aggs", "aggregations", "suggest":
				return fmt.Errorf("日志查询不支持 %s", k)
			}
			if err := forbidESKeys(child); err != nil {
				return err
			}
		}
	case []any:
		for _, child := range x {
			if err := forbidESKeys(child); err != nil {
				return err
			}
		}
	}
	return nil
}

func esTimeFilter(timeField string, user any, from, to time.Time) any {
	rangeQuery := map[string]any{
		"range": map[string]any{
			timeField: map[string]any{
				"gte": from.UTC().Format(time.RFC3339Nano),
				"lte": to.UTC().Format(time.RFC3339Nano),
			},
		},
	}
	if user == nil {
		return rangeQuery
	}
	return map[string]any{"bool": map[string]any{"filter": []any{user, rangeQuery}}}
}

var (
	sigTime  = regexp.MustCompile(`(?i)\d{4}-\d{2}-\d{2}[t ]\d{2}:\d{2}:\d{2}(?:[.,]\d+)?(?:z|[+-]\d{2}:?\d{2})?`)
	sigUUID  = regexp.MustCompile(`\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)
	sigHex   = regexp.MustCompile(`\b[0-9a-f]{16,}\b`)
	sigIP    = regexp.MustCompile(`\b\d{1,3}(?:\.\d{1,3}){3}(?::\d+)?\b`)
	sigNum   = regexp.MustCompile(`\b\d+(?:\.\d+)?\b`)
	sigSpace = regexp.MustCompile(`\s+`)
)

func logSignature(line string) string {
	s := strings.ToLower(line)
	s = sigTime.ReplaceAllString(s, "<time>")
	s = sigUUID.ReplaceAllString(s, "<uuid>")
	s = sigHex.ReplaceAllString(s, "<hex>")
	s = sigIP.ReplaceAllString(s, "<ip>")
	s = sigNum.ReplaceAllString(s, "<n>")
	s = sigSpace.ReplaceAllString(s, " ")
	s = strings.TrimSpace(s)
	if len([]rune(s)) > 160 {
		s = string([]rune(s)[:160])
	}
	return s
}

func logSignatures(lines, baseline []LogLine) []LogSignature {
	base := map[string]int{}
	for _, l := range baseline {
		base[logSignature(l.Line)]++
	}
	byPattern := map[string]*LogSignature{}
	for _, l := range lines {
		p := logSignature(l.Line)
		if p == "" {
			continue
		}
		s, ok := byPattern[p]
		if !ok {
			sample := l.Line
			if len([]rune(sample)) > 300 {
				sample = string([]rune(sample)[:300])
			}
			s = &LogSignature{Pattern: p, Sample: sample, Baseline: base[p], New: base[p] == 0}
			byPattern[p] = s
		}
		s.Count++
		if l.At != "" {
			if s.First == "" || l.At < s.First {
				s.First = l.At
			}
			if l.At > s.Last {
				s.Last = l.At
			}
		}
	}
	out := make([]LogSignature, 0, len(byPattern))
	for _, s := range byPattern {
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Pattern < out[j].Pattern
	})
	if len(out) > 10 {
		out = out[:10]
	}
	return out
}

var esIndexPattern = regexp.MustCompile(`^[a-z0-9._*,-]+$`)

func validESIndex(index string) bool {
	if index == "" || strings.HasPrefix(index, ",") || strings.HasSuffix(index, ",") {
		return false
	}
	for _, part := range strings.Split(index, ",") {
		if !esIndexPattern.MatchString(part) || strings.Contains(part, "..") {
			return false
		}
	}
	return true
}
