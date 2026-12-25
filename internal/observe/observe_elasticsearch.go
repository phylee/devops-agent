package observe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"devops-agent/internal/textutil"
)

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
	headers := c.AuthHeaders()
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
	if err := doJSON(ctx, http.MethodPost, strings.TrimRight(c.URL, "/")+"/"+c.Elastic.Index+"/_search", headers, body, &res); err != nil {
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
			l.Line = textutil.AnyString(v)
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
		return textutil.AnyString(v)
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
	return textutil.AnyString(cur)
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
