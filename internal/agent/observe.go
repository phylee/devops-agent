package agent

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Connection 是一个只读观测入口。认证请求头和旧 Token 保存在本地凭据文件里，不进入 SQLite。
type Connection struct {
	ID, Name, Kind string // grafana | elasticsearch | prometheus | loki
	URL, Token     string
	Headers        map[string]string `json:",omitempty" yaml:"-"`
	Tenant         string            `json:",omitempty" yaml:"-"`
	Grafana        *GrafanaOptions
	Elastic        *ElasticOptions
}

type GrafanaOptions struct {
	OrgID       int
	Datasources []GrafanaDatasource
}

type GrafanaDatasource struct {
	UID, Name, Type string // type: prometheus | loki
}

type ElasticOptions struct {
	Index            string
	TimeField        string
	MessageFields    []string
	LevelField       string
	ServiceField     string
	EnvironmentField string
	Auth             string // apikey | basic | bearer | none
}

// Check 是环境里的一条取证项。Query 为手写 PromQL / LogQL / ES DSL。
type Check struct {
	ID, Title    string
	Kind         string // metric | log | change | version
	Connection   string
	Datasource   string
	Query        string
	Unit, Reduce string
	Min, Max     *float64
	Severity     string // critical | warn | info
	Compare      string // baseline | none
}

type ObservabilityInput struct {
	Revision     string
	Connections  []Connection
	Environments []EnvironmentObservation
}

type EnvironmentObservation struct {
	Name, Service          string
	WindowMinutes          int
	Labels                 map[string]string
	Checks                 []Check
	Recovery               []string
	AllowAgent, AllowAdhoc bool
}

type ObservedEnvironment struct {
	Name, Service          string
	WindowMinutes          int
	Labels                 map[string]string
	Checks                 []Check
	Recovery               []string
	AllowAgent, AllowAdhoc bool
	Deploy                 bool
}

type ObservabilityView struct {
	Revision     string
	Connections  []Connection
	Environments []ObservedEnvironment
}

type LogSignature struct {
	Pattern, Sample, First, Last string
	Count, Baseline              int
	New                          bool
}

type Evidence struct {
	ID, Check, Title, Kind, Source string
	From, To, QueryHash, Status    string
	Value, Baseline, Unit          string
	Samples                        int
	Truncated                      bool
	Issues                         []string
	Preview                        string
	Signatures                     []LogSignature
	Query                          string

	lines []LogLine
}

type Finding struct {
	ID, Check, Title, Severity, Status string
	Value, Baseline, Reason            string
	Evidence                           []string
}

type ChangeEvent struct {
	At, Kind, Title, Ref, URL, Source string
}

type Incident struct {
	ID, Project, Environment, Service string
	Started, Finished                 string
	WindowMinutes                     int
	Verdict, Summary                  string
	Findings                          []Finding
	Evidence                          []Evidence
	Timeline                          []ChangeEvent
	NextChecks                        []string
	RelatedReleases                   []string
	Question, Analysis                string `json:",omitempty"`
}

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

func normalizeConnection(c *Connection) error {
	c.ID = strings.TrimSpace(c.ID)
	c.Name = strings.TrimSpace(c.Name)
	c.Kind = strings.ToLower(strings.TrimSpace(c.Kind))
	c.URL = strings.TrimSpace(c.URL)
	c.Token = strings.TrimSpace(c.Token)
	if err := validateHeaders(c.Headers, c.Token); err != nil {
		return err
	}
	if c.Tenant != "" && (c.Kind != "loki" || !labelValue.MatchString(c.Tenant) || c.Tenant == "." || c.Tenant == "..") {
		return errors.New("Loki 租户 ID 无效")
	}
	if c.ID == "" {
		c.ID = slug(c.Name)
	}
	if c.ID == "" {
		return errors.New("连接缺少 ID 或名称")
	}
	if !labelValue.MatchString(c.ID) {
		return fmt.Errorf("连接 ID 无效: %s", c.ID)
	}
	if c.Name == "" {
		c.Name = c.ID
	}
	switch c.Kind {
	case "grafana", "elasticsearch", "prometheus", "loki":
	default:
		return fmt.Errorf("连接 %s 的类型无效", c.ID)
	}
	if c.URL == "" {
		return fmt.Errorf("连接 %s 缺少地址", c.ID)
	}
	if err := validateEndpoint(c.URL); err != nil {
		return fmt.Errorf("连接 %s: %w", c.ID, err)
	}
	switch c.Kind {
	case "grafana":
		if c.Grafana == nil {
			return fmt.Errorf("连接 %s 缺少 Grafana 配置", c.ID)
		}
		if c.Grafana.OrgID < 0 {
			return fmt.Errorf("连接 %s 的 OrgID 无效", c.ID)
		}
		seen := map[string]bool{}
		for i := range c.Grafana.Datasources {
			ds := &c.Grafana.Datasources[i]
			ds.UID = strings.TrimSpace(ds.UID)
			ds.Name = strings.TrimSpace(ds.Name)
			ds.Type = strings.ToLower(strings.TrimSpace(ds.Type))
			if ds.UID == "" || seen[ds.UID] {
				return fmt.Errorf("连接 %s 的数据源 UID 为空或重复", c.ID)
			}
			seen[ds.UID] = true
			if ds.Name == "" {
				ds.Name = ds.UID
			}
			switch ds.Type {
			case "prometheus", "loki":
			default:
				return fmt.Errorf("连接 %s 的数据源 %s 类型无效（Elasticsearch 请直连）", c.ID, ds.UID)
			}
		}
	case "elasticsearch":
		if c.Elastic == nil {
			c.Elastic = &ElasticOptions{}
		}
		c.Elastic.Index = strings.TrimSpace(c.Elastic.Index)
		c.Elastic.TimeField = strings.TrimSpace(c.Elastic.TimeField)
		if c.Elastic.TimeField == "" {
			c.Elastic.TimeField = "@timestamp"
		}
		if !validESIndex(c.Elastic.Index) {
			return fmt.Errorf("连接 %s 的索引模式无效", c.ID)
		}
		if len(c.Elastic.MessageFields) == 0 {
			c.Elastic.MessageFields = []string{"message"}
		}
		for i := range c.Elastic.MessageFields {
			c.Elastic.MessageFields[i] = strings.TrimSpace(c.Elastic.MessageFields[i])
			if c.Elastic.MessageFields[i] == "" {
				return fmt.Errorf("连接 %s 的消息字段为空", c.ID)
			}
		}
		switch strings.ToLower(strings.TrimSpace(c.Elastic.Auth)) {
		case "", "apikey":
			c.Elastic.Auth = "apikey"
		case "basic", "bearer", "none":
		default:
			return fmt.Errorf("连接 %s 的认证方式无效", c.ID)
		}
	}
	return nil
}

func slug(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	dash := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '.' || r == '-' {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	return strings.Trim(b.String(), "-.")
}

func validateConnections(conns []Connection) error {
	seen := map[string]bool{}
	for i := range conns {
		if err := normalizeConnection(&conns[i]); err != nil {
			return err
		}
		if seen[conns[i].ID] {
			return fmt.Errorf("连接 ID 重复: %s", conns[i].ID)
		}
		seen[conns[i].ID] = true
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

func (e *Engine) Observability(project string) (ObservabilityView, error) {
	p, err := e.Platform(project)
	if err != nil {
		return ObservabilityView{}, err
	}
	view := ObservabilityView{Revision: p.Revision, Connections: effectiveConnections(p), Environments: []ObservedEnvironment{}}
	for _, env := range p.Environments {
		if env.Name == "" {
			continue
		}
		view.Environments = append(view.Environments, ObservedEnvironment{
			Name: env.Name, Service: env.Service, WindowMinutes: env.WindowMinutes, Labels: env.Labels,
			Checks: effectiveChecks(p, env), Recovery: env.Recovery,
			AllowAgent: env.AllowAgent, AllowAdhoc: env.AllowAdhoc, Deploy: kubeDeploy(env),
		})
	}
	return view, nil
}

// SaveObservability 只更新观测连接与检查项，保留同一环境的发布目标。
func (e *Engine) SaveObservability(project string, in ObservabilityInput) error {
	return e.saveObservation(project, in, false)
}
func (e *Engine) SaveObservationDraft(project string, in ObservabilityInput) error {
	return e.saveObservation(project, in, true)
}
func (e *Engine) saveObservation(project string, in ObservabilityInput, check bool) error {
	e.platformMu.Lock()
	defer e.platformMu.Unlock()
	p, err := e.readPlatform(project)
	if err == nil && check && p.Revision != in.Revision {
		return errPlatformChanged
	}
	if err != nil {
		return err
	}
	if err := validateConnections(in.Connections); err != nil {
		return err
	}
	p.Connections = in.Connections
	for _, item := range in.Environments {
		name := strings.TrimSpace(item.Name)
		if name == "" {
			return errors.New("观测环境缺少名称")
		}
		idx := -1
		for i := range p.Environments {
			if p.Environments[i].Name == name {
				idx = i
				break
			}
		}
		if idx < 0 {
			p.Environments = append(p.Environments, Environment{Name: name})
			idx = len(p.Environments) - 1
		}
		env := &p.Environments[idx]
		env.Service = strings.TrimSpace(item.Service)
		env.WindowMinutes = item.WindowMinutes
		env.Labels = item.Labels
		env.Checks = append([]Check(nil), item.Checks...)
		env.Recovery = append([]string(nil), item.Recovery...)
		env.AllowAgent = item.AllowAgent
		env.AllowAdhoc = item.AllowAdhoc
	}
	if err := validateObservability(p); err != nil {
		return err
	}
	return e.savePlatform(project, p)
}

func (e *Engine) TestConnection(project, id string) error {
	p, err := e.Platform(project)
	if err != nil {
		return err
	}
	for _, c := range effectiveConnections(p) {
		if c.ID == id {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			return c.Test(ctx)
		}
	}
	return fmt.Errorf("未找到连接 %s", id)
}

// TestConnectionConfig 测试尚未保存的连接，供配置表单在保存前验证。
func (e *Engine) TestConnectionConfig(c Connection) error {
	if err := normalizeConnection(&c); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return c.Test(ctx)
}

func (e *Engine) Investigate(project, name string) (Incident, error) {
	p, err := e.Platform(project)
	if err != nil {
		return Incident{}, err
	}
	env, err := p.environment(name)
	if err != nil {
		return Incident{}, err
	}
	checks := effectiveChecks(p, env)
	if len(checks) == 0 {
		return Incident{}, errors.New("该环境未配置检查项，请先在排查规则中添加")
	}
	conns := map[string]Connection{}
	for _, c := range effectiveConnections(p) {
		if _, ok := conns[c.ID]; ok {
			return Incident{}, fmt.Errorf("连接 ID 冲突: %s", c.ID)
		}
		conns[c.ID] = c
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	return e.collectIncident(ctx, project, env, checks, conns, false, "")
}

func (e *Engine) collectIncident(ctx context.Context, project string, env Environment, checks []Check, conns map[string]Connection, quick bool, question string) (Incident, error) {
	at := time.Now().UTC()
	window := time.Duration(env.WindowMinutes) * time.Minute

	type outcome struct {
		ev   Evidence
		base *Evidence
	}
	out := make([]outcome, len(checks))
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i := range checks {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			check := checks[i]
			if check.Kind == "change" {
				ev := e.changeEvidence(ctx, project, env, check, conns, at.Add(-6*time.Hour), at)
				out[i] = outcome{ev: ev}
				return
			}
			conn, ok := conns[check.Connection]
			if !ok {
				ev := Evidence{ID: check.ID, Check: check.ID, Title: check.Title, Kind: check.Kind, Status: "error", Issues: []string{"连接未登记: " + check.Connection}}
				out[i] = outcome{ev: ev}
				return
			}
			ev := runEvidence(ctx, conn, env, check, check.ID, at.Add(-window), at)
			var base *Evidence
			if check.Compare == "baseline" {
				b := runEvidence(ctx, conn, env, check, check.ID+".baseline", at.Add(-2*window), at.Add(-window))
				base = &b
			}
			out[i] = outcome{ev: ev, base: base}
		}(i)
	}
	wg.Wait()

	evs := make([]Evidence, 0, len(checks))
	bases := map[string]Evidence{}
	for i := range out {
		ev := out[i].ev
		if ev.ID == "" {
			ev.ID = checks[i].ID
			ev.Check = checks[i].ID
			ev.Title = checks[i].Title
			ev.Kind = checks[i].Kind
		}
		if checks[i].Kind == "log" {
			if out[i].base != nil {
				ev.Signatures = logSignatures(ev.lines, out[i].base.lines)
			} else {
				ev.Signatures = logSignatures(ev.lines, nil)
			}
			if ev.Preview == "" && len(ev.lines) > 0 {
				ev.Preview = logPreview(ev.lines)
			}
		}
		if quick {
			if base := out[i].base; base != nil && base.Status == "ok" {
				ev.Baseline = base.Value
			}
			if ev.Status == "error" {
				ev.Issues = []string{"查询未成功，请核对数据源权限、标签和字段映射"}
			}
		}
		evs = append(evs, ev)
		if quick && out[i].base != nil && out[i].base.Status == "error" {
			out[i].base.Issues = []string{"基线查询失败"}
		}
		if out[i].base != nil {
			bases[checks[i].ID] = *out[i].base
		}
	}
	findings, degraded, missing, recovered := buildFindings(env, checks, evs, bases)
	verdict := "healthy"
	switch {
	case degraded:
		verdict = "degraded"
	case missing:
		verdict = "unknown"
	case recovered:
		verdict = "recovered"
	}
	incident := Incident{
		ID: id(), Project: project, Environment: env.Name, Service: env.Service,
		Started: at.Format(time.RFC3339), Finished: time.Now().UTC().Format(time.RFC3339),
		WindowMinutes: env.WindowMinutes, Verdict: verdict,
		Findings: findings, Evidence: evs, NextChecks: nextChecks(checks, evs, bases, degraded, missing, recovered),
	}
	if quick {
		incident.Question = question
		// Exploratory queries cannot establish a clean bill of health.
		if !degraded {
			incident.Verdict = "unknown"
			incident.NextChecks = append(incident.NextChecks, "临时查询仅用于取证，不能替代健康检查。")
		}
		conns = nil // Only local deployment records belong in this scoped timeline.
	}
	incident.Summary = incidentSummary(incident)
	if quick && incident.Verdict == "unknown" {
		n := 0
		for _, ev := range evs {
			if ev.Status == "ok" {
				n++
			}
		}
		incident.Summary = fmt.Sprintf("%s · %s，%d/%d 项取得样本，未配置完整健康判定规则", env.Name, env.Service, n, len(evs))
	}
	incident.Timeline = e.changeEvents(ctx, project, env, conns, at.Add(-6*time.Hour), at)
	incident.RelatedReleases = relatedReleases(e, project, env, evs)
	if incident.Timeline == nil {
		incident.Timeline = []ChangeEvent{}
	}
	if incident.Findings == nil {
		incident.Findings = []Finding{}
	}
	if incident.Evidence == nil {
		incident.Evidence = []Evidence{}
	}
	if incident.NextChecks == nil {
		incident.NextChecks = []string{}
	}
	if incident.RelatedReleases == nil {
		incident.RelatedReleases = []string{}
	}
	return incident, put(e.db, "incident", incident.ID, incident)
}

func runEvidence(ctx context.Context, conn Connection, env Environment, check Check, evidenceID string, from, to time.Time) Evidence {
	ev := Evidence{
		ID: evidenceID, Check: check.ID, Title: check.Title, Kind: check.Kind,
		Source: conn.Kind, From: from.UTC().Format(time.RFC3339), To: to.UTC().Format(time.RFC3339),
		Query: cutText(check.Query, 2048), QueryHash: digest([]byte(check.Query))[:16], Status: "ok",
	}
	qctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	switch check.Kind {
	case "metric", "version":
		value, labels, samples, err := conn.Metric(qctx, check, env, from, to)
		if err != nil {
			ev.Status = "error"
			ev.Issues = []string{err.Error()}
			return ev
		}
		ev.Samples = samples
		if samples == 0 {
			ev.Status = "empty"
			ev.Issues = []string{"查询没有返回样本"}
			return ev
		}
		if check.Kind == "version" {
			d := labels["digest"]
			if !shaDigest.MatchString(d) {
				ev.Status = "error"
				ev.Issues = []string{"查询结果缺少有效 digest 标签"}
				return ev
			}
			ev.Value = d
			ev.Samples = 1
			return ev
		}
		ev.Value = strconv.FormatFloat(value, 'f', -1, 64)
		ev.Unit = check.Unit
	case "log":
		res, err := conn.Logs(qctx, check, env, from, to)
		if err != nil {
			ev.Status = "error"
			ev.Issues = []string{err.Error()}
			return ev
		}
		for i := range res.Lines {
			line := &res.Lines[i]
			line.Line = redact(maskHeaders(line.Line, conn.Headers))
			if conn.Token != "" {
				line.Line = strings.ReplaceAll(line.Line, conn.Token, "[REDACTED]")
			}
			line.Level = redact(line.Level)
		}
		ev.lines = res.Lines
		ev.Samples = res.Total
		ev.Value = strconv.Itoa(res.Total)
		ev.Truncated = res.Truncated
		ev.Preview = logPreview(res.Lines)
		if res.Total == 0 {
			ev.Status = "empty"
			ev.Issues = []string{"窗口内没有匹配日志"}
		}
	}
	return ev
}

func (e *Engine) changeEvidence(ctx context.Context, project string, env Environment, check Check, conns map[string]Connection, from, to time.Time) Evidence {
	events := e.changeEvents(ctx, project, env, conns, from, to)
	ev := Evidence{
		ID: check.ID, Check: check.ID, Title: check.Title, Kind: "change", Source: "local",
		From: from.UTC().Format(time.RFC3339), To: to.UTC().Format(time.RFC3339),
		Status: "ok", Value: strconv.Itoa(len(events)), Samples: len(events),
		QueryHash: digest([]byte("change"))[:16],
	}
	if len(events) > 0 {
		lines := make([]string, 0, len(events))
		for _, ev := range events {
			if len(lines) >= 20 {
				break
			}
			lines = append(lines, ev.At+" "+ev.Kind+" "+ev.Title)
		}
		ev.Preview = cutText(redact(strings.Join(lines, "\n")), evidenceTextLimit)
	}
	return ev
}

func (e *Engine) changeEvents(ctx context.Context, project string, env Environment, conns map[string]Connection, from, to time.Time) []ChangeEvent {
	out := []ChangeEvent{}
	releases, _ := e.Releases(project)
	for _, r := range releases {
		if r.Environment != env.Name {
			continue
		}
		at := nonEmpty(r.Started, nonEmpty(r.Finished, r.AppliedAt))
		t, err := time.Parse(time.RFC3339, at)
		if err != nil || t.Before(from) || t.After(to) {
			continue
		}
		out = append(out, ChangeEvent{
			At: t.UTC().Format(time.RFC3339), Kind: "release",
			Title: r.Kind + " " + r.State + releaseOrigin(r),
			Ref:   nonEmpty(r.Digest, r.Image), URL: r.RunURL, Source: "local",
		})
	}
	for _, c := range conns {
		if c.Kind != "grafana" {
			continue
		}
		events, err := c.grafanaAnnotations(ctx, from, to)
		if err != nil {
			continue
		}
		out = append(out, events...)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At > out[j].At })
	if len(out) > 50 {
		out = out[:50]
	}
	return out
}

func releaseOrigin(r Release) string {
	if r.SourceRun == "" {
		return ""
	}
	return " · 来源构建 " + redact(r.SourceRun)
}
func buildFindings(env Environment, checks []Check, evs []Evidence, bases map[string]Evidence) ([]Finding, bool, bool, bool) {
	byCheck := map[string]Evidence{}
	for _, ev := range evs {
		byCheck[ev.Check] = ev
	}
	findings := []Finding{}
	degraded, missing, recovered := false, false, false
	add := func(check Check, status, title, value, baseline, reason string, evidenceID string) {
		findings = append(findings, Finding{
			ID: fmt.Sprintf("%s.%d", check.ID, len(findings)), Check: check.ID, Title: title,
			Severity: check.Severity, Status: status, Value: value, Baseline: baseline, Reason: reason,
			Evidence: []string{evidenceID},
		})
	}
	for _, check := range checks {
		ev, ok := byCheck[check.ID]
		if !ok {
			continue
		}
		important := check.Severity != "info"
		if ev.Status != "ok" {
			if check.Kind == "log" && ev.Status == "empty" {
				continue
			}
			if important {
				missing = true
			}
			reason := strings.Join(ev.Issues, "；")
			if reason == "" {
				reason = "未取得有效证据"
			}
			add(check, "unknown", check.Title+" 证据不足", ev.Value, "", reason, ev.ID)
			continue
		}
		switch check.Kind {
		case "metric", "version":
			value, _ := strconv.ParseFloat(ev.Value, 64)
			breach := false
			reason := ""
			if check.Kind == "version" {
				if check.Compare == "baseline" {
					if base, ok := bases[check.ID]; ok && base.Status == "ok" && base.Value != "" && base.Value != ev.Value {
						add(check, "suspect", "运行版本在窗口内变化", ev.Value, base.Value, "相邻窗口 digest 不同，变更相关性待验证", ev.ID)
					}
				}
			} else {
				if check.Max != nil && value > *check.Max {
					breach = true
					reason = fmt.Sprintf("当前值 %s 超过上限 %s", ev.Value, strconv.FormatFloat(*check.Max, 'f', -1, 64))
				}
				if check.Min != nil && value < *check.Min {
					breach = true
					if reason != "" {
						reason += "；"
					}
					reason += fmt.Sprintf("当前值 %s 低于下限 %s", ev.Value, strconv.FormatFloat(*check.Min, 'f', -1, 64))
				}
			}
			if breach {
				if check.Severity != "info" {
					degraded = true
				}
				baseline := ""
				if base, ok := bases[check.ID]; ok {
					baseline = base.Value
				}
				if baseline != "" {
					reason += "；基线 " + baseline
				}
				add(check, "breach", check.Title+" 越过阈值", ev.Value, baseline, reason, ev.ID)
			} else if check.Kind != "version" {
				if base, ok := bases[check.ID]; ok {
					if base.Status == "ok" && breachValue(check, base.Value) {
						if len(env.Recovery) == 0 || containsString(env.Recovery, check.ID) {
							recovered = true
						}
						add(check, "recovered", check.Title+" 已恢复", ev.Value, base.Value, "基线窗口越界，当前窗口回到阈值内", ev.ID)
					} else if base.Status != "ok" {
						add(check, "info", "基线证据不可用", ev.Value, "", strings.Join(base.Issues, "；"), ev.ID)
					} else if changedEnough(ev.Value, base.Value) {
						add(check, "suspect", check.Title+" 相对基线变化", ev.Value, base.Value, "变化幅度超过 50%，需要结合日志与变更判断", ev.ID)
					}
				}
			}
		case "log":
			total, _ := strconv.Atoi(ev.Value)
			if total > 0 {
				status := "suspect"
				if check.Severity == "critical" {
					status = "breach"
					degraded = true
				}
				baseline := ""
				if base, ok := bases[check.ID]; ok {
					baseline = base.Value
				}
				add(check, status, fmt.Sprintf("%s 命中 %d 条", check.Title, total), ev.Value, baseline, "窗口内存在匹配日志，查看签名与样例", ev.ID)
				for _, sig := range ev.Signatures {
					if sig.New && len(findings) < 12 {
						add(check, "info", "新增日志签名", strconv.Itoa(sig.Count), "", cutText(sig.Pattern, 300), ev.ID)
						break
					}
				}
			}
		case "change":
			if ev.Samples > 0 {
				add(check, "info", fmt.Sprintf("窗口内有 %d 个变更", ev.Samples), ev.Value, "", "发布/注解与异常时间重合时，按变更相关性排查", ev.ID)
			}
		}
	}
	sort.SliceStable(findings, func(i, j int) bool {
		return severityRank(findings[i].Severity) > severityRank(findings[j].Severity)
	})
	return findings, degraded, missing, recovered
}

func breachValue(check Check, raw string) bool {
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return false
	}
	if check.Max != nil && v > *check.Max {
		return true
	}
	if check.Min != nil && v < *check.Min {
		return true
	}
	return false
}

func changedEnough(a, b string) bool {
	x, err1 := strconv.ParseFloat(a, 64)
	y, err2 := strconv.ParseFloat(b, 64)
	if err1 != nil || err2 != nil || y == 0 {
		return false
	}
	return math.Abs(x-y)/math.Abs(y) > 0.5
}

func containsString(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}

func severityRank(s string) int {
	switch s {
	case "critical":
		return 3
	case "warn":
		return 2
	case "info":
		return 1
	}
	return 0
}

func incidentSummary(v Incident) string {
	switch v.Verdict {
	case "degraded":
		for _, f := range v.Findings {
			if f.Status == "breach" {
				return fmt.Sprintf("%s 在最近 %d 分钟出现异常：%s", v.Environment, v.WindowMinutes, f.Title)
			}
		}
		return fmt.Sprintf("%s 在最近 %d 分钟出现异常", v.Environment, v.WindowMinutes)
	case "unknown":
		return "关键证据缺失，无法判定环境是否健康"
	case "recovered":
		return "异常指标已回到阈值内，基线窗口曾越界"
	default:
		return "所有必需检查通过"
	}
}

func nextChecks(checks []Check, evs []Evidence, bases map[string]Evidence, degraded, missing, recovered bool) []string {
	out := []string{}
	seen := map[string]bool{}
	add := func(s string) {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	if missing {
		names := []string{}
		for _, check := range checks {
			for _, ev := range evs {
				if ev.Check == check.ID && ev.Status != "ok" && check.Severity != "info" {
					names = append(names, check.Title)
				}
			}
		}
		add("补查失败或无数据的检查项：" + strings.Join(names, "、"))
	}
	versionChanged := false
	for _, check := range checks {
		if check.Kind == "version" {
			if base, ok := bases[check.ID]; ok && base.Status == "ok" {
				for _, ev := range evs {
					if ev.Check == check.ID && ev.Value != base.Value {
						versionChanged = true
					}
				}
			}
		}
	}
	if versionChanged {
		add("对比新旧实例的同一路由，核对变更前错误是否已存在")
		add("评估回退到上一个已验证摘要，或前向修复")
	}
	for _, ev := range evs {
		title := strings.ToLower(ev.Title)
		if ev.Status == "ok" && strings.Contains(title, "错误") {
			add("按路由、实例和状态码拆分错误率，确认影响范围")
		}
		if ev.Status == "ok" && (strings.Contains(title, "延迟") || strings.Contains(title, "耗时")) {
			add("检查下游依赖、连接池与数据库慢查询")
		}
		for _, sig := range ev.Signatures {
			if sig.New {
				add("按新增日志签名定位代码入口：" + cutText(sig.Pattern, 120))
				break
			}
		}
	}
	if degraded {
		add("扩展时间窗并补充日志/指标检查，确认是否已恢复")
	}
	if len(out) == 0 {
		add("保持观察；若指标异常，补充日志检查或扩大时间窗")
	}
	return out
}

func relatedReleases(e *Engine, project string, env Environment, evs []Evidence) []string {
	digests := map[string]bool{}
	for _, ev := range evs {
		if ev.Kind == "version" && ev.Status == "ok" && ev.Value != "" {
			digests[ev.Value] = true
		}
	}
	out := []string{}
	releases, _ := e.Releases(project)
	for _, r := range releases {
		if r.Environment != env.Name {
			continue
		}
		if digests[r.Digest] || digests[r.Previous] || (r.Image != "" && digests[imageDigest(r.Image)]) {
			out = append(out, r.ID+" "+r.State+" "+nonEmpty(r.RunURL, r.Image))
		}
	}
	return out
}

func logPreview(lines []LogLine) string {
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		if len(out) >= 20 {
			break
		}
		parts := []string{}
		if l.At != "" {
			parts = append(parts, l.At)
		}
		if l.Level != "" {
			parts = append(parts, "["+l.Level+"]")
		}
		parts = append(parts, l.Line)
		out = append(out, strings.Join(parts, " "))
	}
	return cutText(redact(strings.Join(out, "\n")), evidenceTextLimit)
}

func (e *Engine) Incidents(project string) ([]Incident, error) {
	vs, err := list[Incident](e, "incident")
	if err != nil {
		return nil, err
	}
	out := []Incident{}
	for _, v := range vs {
		if v.Project == project {
			out = append(out, v)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Started > out[j].Started })
	return out, nil
}

func (e *Engine) IncidentByID(id string) (Incident, error) {
	return get[Incident](e, "incident", id)
}
