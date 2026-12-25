package observe

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
)

const (
	queryTimeout      = 15 * time.Second
	EvidenceTextLimit = 16 << 10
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
	return c.GrafanaAnnotations(ctx, from, to)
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
