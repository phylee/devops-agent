package agent

import (
	"errors"
	"fmt"
	"strings"
)

func effectiveConnections(p Platform) []Connection {
	out := append([]Connection(nil), p.Connections...)
	has := func(kind, raw string) bool {
		for _, c := range out {
			if c.Kind == kind && strings.TrimRight(c.URL, "/") == strings.TrimRight(raw, "/") {
				return true
			}
		}
		return false
	}
	if p.Prometheus != "" && !has("prometheus", p.Prometheus) {
		out = append(out, Connection{ID: "legacy-prometheus", Name: "Prometheus", Kind: "prometheus", URL: p.Prometheus, Token: p.TelemetryToken})
	}
	if p.Loki != "" && !has("loki", p.Loki) {
		out = append(out, Connection{ID: "legacy-loki", Name: "Loki", Kind: "loki", URL: p.Loki, Token: p.TelemetryToken})
	}
	return out
}

func effectiveChecks(p Platform, env Environment) []Check {
	if len(env.Checks) > 0 {
		out := make([]Check, len(env.Checks))
		copy(out, env.Checks)
		for i := range out {
			_ = normalizeCheck(&out[i])
		}
		return out
	}
	out := []Check{}
	if env.CurrentDigestQuery != "" {
		out = append(out, Check{ID: "version", Title: "运行版本", Kind: "version", Connection: "legacy-prometheus", Query: env.CurrentDigestQuery, Severity: "critical", Compare: "baseline"})
	}
	if env.RequestCountQuery != "" {
		out = append(out, Check{ID: "requests", Title: "请求数", Kind: "metric", Connection: "legacy-prometheus", Query: env.RequestCountQuery, Min: floatPtr(env.MinRequests), Unit: "次", Severity: "warn", Compare: "baseline"})
	}
	if env.ErrorRateQuery != "" {
		out = append(out, Check{ID: "error_rate", Title: "错误率", Kind: "metric", Connection: "legacy-prometheus", Query: env.ErrorRateQuery, Max: floatPtr(env.MaxErrorRate), Unit: "ratio", Severity: "critical", Compare: "baseline"})
	}
	if env.LatencyQuery != "" {
		out = append(out, Check{ID: "latency", Title: "延迟", Kind: "metric", Connection: "legacy-prometheus", Query: env.LatencyQuery, Max: floatPtr(env.MaxLatency), Unit: "s", Severity: "warn", Compare: "baseline"})
	}
	if env.SuccessQuery != "" {
		out = append(out, Check{ID: "success", Title: "业务成功率", Kind: "metric", Connection: "legacy-prometheus", Query: env.SuccessQuery, Min: floatPtr(env.MinSuccess), Unit: "ratio", Severity: "critical", Compare: "baseline"})
	}
	if p.Loki != "" {
		out = append(out, Check{ID: "logs", Title: "错误日志", Kind: "log", Connection: "legacy-loki", Query: `{service="$service",environment="$environment"}`, Severity: "info", Compare: "baseline"})
	}
	return out
}

func floatPtr(v float64) *float64 { return &v }

func normalizeCheck(c *Check) error {
	c.ID = strings.TrimSpace(c.ID)
	c.Title = strings.TrimSpace(c.Title)
	c.Kind = strings.ToLower(strings.TrimSpace(c.Kind))
	c.Connection = strings.TrimSpace(c.Connection)
	c.Datasource = strings.TrimSpace(c.Datasource)
	c.Query = strings.TrimSpace(c.Query)
	c.Unit = strings.TrimSpace(c.Unit)
	c.Reduce = strings.ToLower(strings.TrimSpace(c.Reduce))
	c.Severity = strings.ToLower(strings.TrimSpace(c.Severity))
	c.Compare = strings.ToLower(strings.TrimSpace(c.Compare))
	if c.ID == "" {
		return errors.New("检查项缺少 ID")
	}
	if !labelValue.MatchString(c.ID) {
		return fmt.Errorf("检查项 ID 无效: %s", c.ID)
	}
	if c.Title == "" {
		c.Title = c.ID
	}
	switch c.Kind {
	case "metric", "log", "change", "version":
	default:
		return fmt.Errorf("检查项 %s 的类型无效", c.ID)
	}
	if c.Severity == "" {
		c.Severity = "warn"
	}
	switch c.Severity {
	case "critical", "warn", "info":
	default:
		return fmt.Errorf("检查项 %s 的严重级别无效", c.ID)
	}
	if c.Compare == "" {
		c.Compare = "baseline"
	}
	if c.Compare != "baseline" && c.Compare != "none" {
		return fmt.Errorf("检查项 %s 的比较方式无效", c.ID)
	}
	switch c.Reduce {
	case "", "sum", "avg", "max", "min", "last":
	default:
		return fmt.Errorf("检查项 %s 的 Reduce 无效", c.ID)
	}
	if len(c.Query) > 8192 {
		return fmt.Errorf("检查项 %s 的查询过长", c.ID)
	}
	if c.Kind != "change" && c.Query == "" {
		return fmt.Errorf("检查项 %s 缺少查询语句", c.ID)
	}
	if c.Min != nil && c.Max != nil && *c.Min > *c.Max {
		return fmt.Errorf("检查项 %s 的最小值大于最大值", c.ID)
	}
	return nil
}

func validateCheckSource(c Check, conns map[string]Connection) error {
	conn, ok := conns[c.Connection]
	if c.Kind == "change" {
		return nil
	}
	if !ok {
		return fmt.Errorf("检查项 %s 引用了未登记连接 %s", c.ID, c.Connection)
	}
	switch c.Kind {
	case "metric", "version":
		if conn.Kind != "grafana" && conn.Kind != "prometheus" {
			return fmt.Errorf("检查项 %s 需要 Grafana 或 Prometheus 连接", c.ID)
		}
		if conn.Kind == "grafana" {
			ds, err := conn.grafanaDatasource(c.Datasource)
			if err != nil {
				return fmt.Errorf("检查项 %s: %w", c.ID, err)
			}
			if ds.Type != "prometheus" {
				return fmt.Errorf("检查项 %s 的 Grafana 数据源必须为 Prometheus", c.ID)
			}
		}
	case "log":
		switch conn.Kind {
		case "grafana", "elasticsearch", "loki":
		default:
			return fmt.Errorf("检查项 %s 需要 Grafana、Elasticsearch 或 Loki 连接", c.ID)
		}
		if conn.Kind == "grafana" {
			ds, err := conn.grafanaDatasource(c.Datasource)
			if err != nil {
				return fmt.Errorf("检查项 %s: %w", c.ID, err)
			}
			if ds.Type != "loki" {
				return fmt.Errorf("检查项 %s 的 Grafana 数据源必须为 Loki", c.ID)
			}
		}
	}
	return nil
}

func validateObservability(p Platform) error {
	if err := validateConnections(p.Connections); err != nil {
		return err
	}
	conns := map[string]Connection{}
	for _, c := range effectiveConnections(p) {
		if _, ok := conns[c.ID]; ok {
			return fmt.Errorf("连接 ID 冲突: %s", c.ID)
		}
		conns[c.ID] = c
	}
	seen := map[string]bool{}
	for i := range p.Environments {
		env := &p.Environments[i]
		if !labelValue.MatchString(env.Name) || !labelValue.MatchString(env.Service) {
			return fmt.Errorf("环境 %q 的名称或服务名无效", env.Name)
		}
		if seen[env.Name] {
			return fmt.Errorf("环境名称重复: %s", env.Name)
		}
		seen[env.Name] = true
		if env.WindowMinutes < 1 || env.WindowMinutes > 1440 {
			return fmt.Errorf("环境 %s 的观测窗口须在 1–1440 分钟之间", env.Name)
		}
		for k, v := range env.Labels {
			if !labelValue.MatchString(k) || !labelValue.MatchString(v) {
				return fmt.Errorf("环境 %s 的标签 %q 无效", env.Name, k)
			}
		}
		if len(env.Checks) > 32 {
			return fmt.Errorf("环境 %s 最多配置 32 个检查项", env.Name)
		}
		ids := map[string]bool{}
		for j := range env.Checks {
			if err := normalizeCheck(&env.Checks[j]); err != nil {
				return err
			}
			c := env.Checks[j]
			if ids[c.ID] {
				return fmt.Errorf("环境 %s 的检查项 ID 重复: %s", env.Name, c.ID)
			}
			ids[c.ID] = true
			if err := validateCheckSource(c, conns); err != nil {
				return err
			}
		}
		for _, id := range env.Recovery {
			if !ids[id] {
				return fmt.Errorf("环境 %s 的恢复判定引用了未知检查项 %s", env.Name, id)
			}
		}
	}
	return nil
}
