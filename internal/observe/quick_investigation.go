package observe

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

type InvestigationScope struct {
	Service, Environment string
	Minutes              int
}
type SourceChoice struct {
	Connection, UID, Index, Service, Environment, Tenant, Timestamp, Message string
}
type QuickRequest struct {
	Auto               bool
	Revision, Question string
	Scope              InvestigationScope
	Sources            []SourceChoice
}

func ValidObservationLabel(label string) bool {
	if label == "" || len(label) > 120 || strings.HasPrefix(label, "__") {
		return false
	}
	for i, c := range label {
		if c != '_' && !(c >= 'a' && c <= 'z') && !(c >= 'A' && c <= 'Z') && !(i > 0 && c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

func (s ObservationSource) Checks(c *Connection, env Environment) ([]Check, error) {
	if c.Kind == "grafana" {
		g := *c.Grafana
		g.Datasources = []GrafanaDatasource{{UID: s.UID, Name: s.Name, Type: s.Kind}}
		c.Grafana = &g
	}
	if s.Kind == "elasticsearch" {
		if s.Timestamp == "" || s.Message == "" {
			return nil, errors.New("索引缺少时间或日志消息字段")
		}
		opt := *c.Elastic
		opt.Index, opt.TimeField, opt.MessageFields, opt.ServiceField, opt.EnvironmentField = s.Index, s.Timestamp, []string{s.Message}, s.Service, s.Environment
		c.Elastic = &opt
		filters := []any{map[string]any{"term": map[string]string{s.Service: env.Service}}}
		if s.Environment != "" {
			filters = append(filters, map[string]any{"term": map[string]string{s.Environment: env.Name}})
		}
		query, _ := json.Marshal(map[string]any{"bool": map[string]any{"filter": filters}})
		errorsQuery, _ := json.Marshal(map[string]any{"bool": map[string]any{"filter": filters, "must": map[string]any{"match": map[string]string{s.Message: "error exception timeout fatal 500 502 503 504"}}}})
		return []Check{{Title: "错误关键词日志", Kind: "log", Query: string(errorsQuery)}, {Title: "服务日志", Kind: "log", Query: string(query)}}, nil
	}
	selector := fmt.Sprintf(`%s="%s"`, s.Service, env.Service)
	if s.Environment != "" {
		selector += fmt.Sprintf(`,%s="%s"`, s.Environment, env.Name)
	}
	if s.Kind == "loki" {
		return []Check{{Title: "错误日志", Kind: "log", Query: "{" + selector + `} |~ "(?i)error|exception|fatal|timeout|5[0-9][0-9]"`}}, nil
	}
	var result []Check
	if ContainsString(s.Metrics, "up") || len(s.Metrics) == 0 {
		result = append(result, Check{Title: "采集目标在线状态", Kind: "metric", Query: "min(up{" + selector + "})", Min: FloatPtr(1)})
	}
	if m := pickField(s.Metrics, "http_requests_total", "http_server_requests_seconds_count", "http_request_duration_seconds_count"); m != "" {
		rate := func(filter string) string { return fmt.Sprintf("sum(rate(%s{%s}[%dm]))", m, filter, env.WindowMinutes) }
		result = append(result, Check{Title: "每秒请求数", Kind: "metric", Query: rate(selector)})
		if status := pickField(s.Labels, "status", "code", "status_code", "http_status_code"); status != "" {
			result = append(result, Check{Title: "5xx 占比", Kind: "metric", Unit: "ratio", Query: rate(selector+","+status+`=~"5.."`) + " / " + rate(selector)})
		}
	}
	if m := pickField(s.Metrics, "http_request_duration_seconds_bucket", "http_server_requests_seconds_bucket"); m != "" {
		result = append(result, Check{Title: "P95 响应时间", Kind: "metric", Unit: "s", Query: fmt.Sprintf("histogram_quantile(0.95,sum by (le) (rate(%s{%s}[%dm])))", m, selector, env.WindowMinutes)})
	}
	if len(result) == 0 {
		return nil, errors.New("没有匹配的常用指标，请尝试自动诊断")
	}
	return result, nil
}
