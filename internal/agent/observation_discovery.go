package agent

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"devops-agent/internal/textutil"
)

// Discovery exposes only query metadata. Never return datasource URLs or credentials.
type ObservationSource struct {
	Kind, UID, Name, Index                   string
	Labels, Metrics                          []string
	Values                                   map[string][]string
	Fields, Dates                            []string
	Service, Environment, Timestamp, Message string
	Warning                                  string
}
type ObservationDiscovery struct {
	Sources  []ObservationSource
	Warnings []string
}

func (e *Engine) DiscoverObservation(c Connection) (ObservationDiscovery, error) {
	return discoverWithContext(context.Background(), c)
}
func discoverWithContext(parent context.Context, c Connection) (ObservationDiscovery, error) {
	if err := normalizeConnection(&c); err != nil {
		return ObservationDiscovery{}, err
	}
	ctx, cancel := context.WithTimeout(parent, queryTimeout)
	defer cancel()
	return discoverObservation(ctx, c)
}

func discoverObservation(ctx context.Context, c Connection) (ObservationDiscovery, error) {
	var out ObservationDiscovery
	base := strings.TrimRight(c.URL, "/")
	headers := c.authHeaders()
	switch c.Kind {
	case "grafana":
		var list []GrafanaDatasource
		if err := doJSON(ctx, http.MethodGet, base+"/api/datasources", headers, nil, &list); err != nil {
			if c.Grafana == nil || len(c.Grafana.Datasources) == 0 {
				return out, err
			}
			list = c.Grafana.Datasources
			out.Warnings = append(out.Warnings, "无法列出 Grafana 数据源，使用已登记的 UID")
		}
		for _, ds := range list {
			if (ds.Type != "prometheus" && ds.Type != "loki") || !labelValue.MatchString(ds.UID) || strings.Contains(ds.UID, "..") || ds.UID == "." {
				continue
			}
			if len(out.Sources) >= 12 {
				out.Warnings = append(out.Warnings, "仅显示前 12 个可用数据源")
				break
			}
			out.Sources = append(out.Sources, ObservationSource{Kind: ds.Type, UID: ds.UID, Name: textutil.CutText(ds.Name, 160)})
		}
	case "elasticsearch":
		return discoverIndices(ctx, c)
	case "prometheus", "loki":
		out.Sources = []ObservationSource{{Kind: c.Kind, Name: c.Name}}
	default:
		return out, errors.New("不支持的观测平台")
	}
	if len(out.Sources) == 0 {
		return out, errors.New("未发现 Prometheus 或 Loki 数据源，请检查读取权限")
	}
	for i := range out.Sources {
		s := &out.Sources[i]
		endpoint := base
		if s.UID != "" {
			endpoint += "/api/datasources/proxy/uid/" + url.PathEscape(s.UID)
		}
		if s.Kind == "loki" {
			endpoint += "/loki"
		}
		if err := s.discoverLabels(ctx, endpoint+"/api/v1", headers); err != nil {
			if c.Kind != "grafana" {
				return out, err
			}
			s.Warning = "无法读取代理标签，请检查数据源代理权限"
		}
	}
	return out, nil
}

func labelList(ctx context.Context, endpoint string, h map[string]string) ([]string, error) {
	var res struct {
		Status string
		Data   []string
	}
	if err := doJSON(ctx, http.MethodGet, endpoint, h, nil, &res); err != nil {
		return nil, err
	}
	if res.Status != "success" {
		return nil, errors.New("标签接口未返回 success")
	}
	return res.Data, nil
}
func pickField(names []string, options ...string) string {
	for _, option := range options {
		if option != "" && containsString(names, option) {
			return option
		}
	}
	return ""
}
func limitedNames(names []string, n int) []string {
	out := []string{}
	for _, name := range names {
		if len(name) > 0 && len(name) <= 160 {
			out = append(out, name)
			if len(out) == n {
				break
			}
		}
	}
	return out
}
func (s *ObservationSource) discoverLabels(ctx context.Context, base string, h map[string]string) error {
	labels, err := labelList(ctx, base+"/labels", h)
	if err != nil {
		return err
	}
	s.Service = pickField(labels, "service_name", "service", "app", "application", "job")
	s.Environment = pickField(labels, "environment", "env", "namespace", "cluster")
	s.Labels = limitedNames(labels, 150)
	for _, k := range []string{s.Service, s.Environment, "status", "code", "status_code", "http_status_code"} {
		if k != "" && containsString(labels, k) && !containsString(s.Labels, k) {
			s.Labels = append(s.Labels, k)
		}
	}
	s.Values = map[string][]string{}
	for _, key := range []string{"__name__", s.Service, s.Environment, "job", "instance", "namespace"} {
		if key == "" || !containsString(labels, key) && key != "__name__" || key == "__name__" && s.Kind != "prometheus" {
			continue
		}
		if _, ok := s.Values[key]; ok {
			continue
		}
		values, err := labelList(ctx, base+"/label/"+key+"/values", h)
		if err != nil {
			s.Warning = "部分标签值不可读，请核对查询范围"
			continue
		}
		if key == "__name__" {
			for _, m := range []string{"up", "http_requests_total", "http_server_requests_seconds_count", "http_request_duration_seconds_count", "http_request_duration_seconds_bucket", "http_server_requests_seconds_bucket"} {
				if containsString(values, m) {
					s.Metrics = append(s.Metrics, m)
				}
			}
			for _, m := range limitedNames(values, 100) {
				if !containsString(s.Metrics, m) {
					s.Metrics = append(s.Metrics, m)
				}
			}
		} else {
			s.Values[key] = limitedNames(values, 80)
		}
	}
	return nil
}

type mappingField struct {
	Type               string
	Properties, Fields map[string]mappingField
}

func mappingNames(fields map[string]mappingField, prefix string, depth int, types map[string]string) {
	if depth > 8 {
		return
	}
	for k, v := range fields {
		name := prefix + k
		if !labelValue.MatchString(name) {
			continue
		}
		if v.Type != "" {
			types[name] = v.Type
		}
		mappingNames(v.Properties, name+".", depth+1, types)
		mappingNames(v.Fields, name+".", depth+1, types)
	}
}
func discoverIndices(ctx context.Context, c Connection) (ObservationDiscovery, error) {
	var out ObservationDiscovery
	var mappings map[string]struct{ Mappings mappingField }
	endpoint := strings.TrimRight(c.URL, "/") + "/_mapping?filter_path=*.mappings.properties"
	if err := doJSON(ctx, http.MethodGet, endpoint, c.authHeaders(), nil, &mappings); err != nil {
		return out, fmt.Errorf("无法读取索引映射，请核对元数据权限: %w", err)
	}
	var indices []string
	for index := range mappings {
		if validESIndex(index) && !strings.ContainsAny(index, "*,") && !strings.HasPrefix(index, ".") && len(index) <= 255 {
			indices = append(indices, index)
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(indices)))
	for _, index := range indices {
		types := map[string]string{}
		mappingNames(mappings[index].Mappings.Properties, "", 0, types)
		var names, dates []string
		for name, t := range types {
			if t == "date" || t == "date_nanos" {
				dates = append(dates, name)
			}
			names = append(names, name)
		}
		sort.Strings(names)
		sort.Strings(dates)
		opt := c.Elastic
		s := ObservationSource{Kind: c.Kind, Index: index, Name: index, Fields: limitedNames(names, 180), Dates: limitedNames(dates, 80)}
		s.Timestamp = pickField(dates, opt.TimeField, "@timestamp", "timestamp", "time", "event.created", "datetime")
		if s.Timestamp == "" && len(dates) == 1 {
			s.Timestamp = dates[0]
		}
		s.Message = pickField(names, append(append([]string{}, opt.MessageFields...), "message", "msg", "log.message", "body", "log", "event.original")...)
		s.Service = pickField(names, "service.name.keyword", "service.name", opt.ServiceField+".keyword", opt.ServiceField, "service.keyword", "service", "app.keyword", "app", "kubernetes.labels.app")
		s.Environment = pickField(names, "service.environment", opt.EnvironmentField+".keyword", opt.EnvironmentField, "environment.keyword", "environment", "env.keyword", "env", "kubernetes.namespace", "namespace")
		for _, k := range []string{s.Service, s.Environment, s.Message} {
			if k != "" && !containsString(s.Fields, k) {
				s.Fields = append(s.Fields, k)
			}
		}
		if s.Timestamp != "" && !containsString(s.Dates, s.Timestamp) {
			s.Dates = append(s.Dates, s.Timestamp)
		}
		if s.Timestamp == "" || s.Message == "" || s.Service == "" {
			s.Warning = "字段匹配不完整，请手动选择时间、消息和服务字段"
		}
		out.Sources = append(out.Sources, s)
		if len(out.Sources) == 50 {
			out.Warnings = append(out.Warnings, "最多展示 50 个索引")
			break
		}
	}
	if len(out.Sources) == 0 {
		return out, errors.New("没有可读取的业务索引映射")
	}
	return out, nil
}
