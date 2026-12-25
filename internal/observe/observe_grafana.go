package observe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"devops-agent/internal/httpclient"
)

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
	headers := c.AuthHeaders()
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
	if err := doJSON(ctx, http.MethodPost, strings.TrimRight(c.URL, "/")+"/api/ds/query", headers, body, &res); err != nil {
		return nil, err
	}
	if len(res.Results) == 0 {
		return nil, errors.New("Grafana 未返回查询结果")
	}
	out := []grafanaFrame{}
	for _, r := range res.Results {
		if r.Error != "" {
			return nil, errors.New(httpclient.MaskHeaders(r.Error, headers))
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

func (c Connection) GrafanaAnnotations(ctx context.Context, from, to time.Time) ([]ChangeEvent, error) {
	headers := c.AuthHeaders()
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
	if err := doJSON(ctx, http.MethodGet, strings.TrimRight(c.URL, "/")+"/api/annotations?"+params.Encode(), headers, nil, &out); err != nil {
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
