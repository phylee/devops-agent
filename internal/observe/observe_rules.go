package observe

import (
	"errors"
	"fmt"
	"strings"

	"devops-agent/internal/identity"
)

func FloatPtr(v float64) *float64 { return &v }

func NormalizeCheck(c *Check) error {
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
	if !identity.LabelValue.MatchString(c.ID) {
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

func ValidateCheckSource(c Check, conns map[string]Connection) error {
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
