package agent

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func saveObs(t *testing.T, e *Engine, project string, conns []Connection, envs []EnvironmentObservation) {
	t.Helper()
	if err := e.SaveObservability(project, ObservabilityInput{Connections: conns, Environments: envs}); err != nil {
		t.Fatal(err)
	}
}

func TestObservabilityWithoutDeploy(t *testing.T) {
	e := engine(t)
	conns := []Connection{{
		ID: "grafana", Name: "Grafana", Kind: "grafana", URL: "http://127.0.0.1:1",
		Grafana: &GrafanaOptions{Datasources: []GrafanaDatasource{{UID: "prom", Type: "prometheus"}}},
	}}
	envs := []EnvironmentObservation{{
		Name: "staging", Service: "checkout", WindowMinutes: 10,
		Checks: []Check{{
			ID: "requests", Title: "请求数", Kind: "metric", Connection: "grafana", Datasource: "prom",
			Query: "sum(rate(http_requests_total[5m]))", Min: floatPtr(1), Severity: "warn",
		}},
	}}
	saveObs(t, e, "p", conns, envs)

	p, err := e.Platform("p")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Environments) != 1 || kubeDeploy(p.Environments[0]) {
		t.Fatalf("observability-only environment marked deployable: %+v", p.Environments)
	}
	view, err := e.Observability("p")
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Environments) != 1 || len(view.Environments[0].Checks) != 1 {
		t.Fatalf("unexpected view: %+v", view)
	}
	if _, err = e.PrepareRelease("p", "staging", "发布", "", "sha256:"+strings.Repeat("a", 64)); err == nil {
		t.Fatal("observability-only environment should not be releasable")
	}
	envs[0].Checks[0].Connection = "missing"
	if err = e.SaveObservability("p", ObservabilityInput{Connections: conns, Environments: envs}); err == nil {
		t.Fatal("expected missing connection to be rejected")
	}
}

func TestGrafanaInvestigation(t *testing.T) {
	e := engine(t)
	digest := "sha256:" + strings.Repeat("b", 64)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/health":
			_, _ = w.Write([]byte(`{"database":"ok","version":"11.0"}`))
		case r.URL.Path == "/api/annotations":
			_, _ = w.Write([]byte(`[]`))
		case r.URL.Path == "/api/ds/query":
			var body struct {
				Queries []struct {
					Expr string `json:"expr"`
				} `json:"queries"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode query: %v", err)
				return
			}
			expr := ""
			if len(body.Queries) > 0 {
				expr = body.Queries[0].Expr
			}
			value := 0.0
			labels := map[string]string{}
			switch {
			case strings.Contains(expr, "deployment_info"):
				value = 1
				labels["digest"] = digest
			case strings.Contains(expr, "errors"):
				value = 0.02
			case strings.Contains(expr, "requests"):
				value = 120
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": map[string]any{"A": map[string]any{"frames": []any{map[string]any{
					"schema": map[string]any{"fields": []any{
						map[string]any{"name": "Time", "type": "time"},
						map[string]any{"name": "Value", "type": "number", "labels": labels},
					}},
					"data": map[string]any{"values": []any{[]any{time.Now().UnixMilli()}, []any{value}}},
				}}}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	conns := []Connection{{
		ID: "grafana", Name: "Grafana", Kind: "grafana", URL: server.URL,
		Grafana: &GrafanaOptions{Datasources: []GrafanaDatasource{{UID: "prom", Type: "prometheus"}}},
	}}
	envs := []EnvironmentObservation{{
		Name: "staging", Service: "checkout", WindowMinutes: 10,
		Checks: []Check{
			{ID: "version", Title: "运行版本", Kind: "version", Connection: "grafana", Datasource: "prom", Query: "deployment_info", Severity: "critical"},
			{ID: "requests", Title: "请求数", Kind: "metric", Connection: "grafana", Datasource: "prom", Query: "requests", Min: floatPtr(50), Severity: "warn"},
			{ID: "errors", Title: "错误率", Kind: "metric", Connection: "grafana", Datasource: "prom", Query: "errors", Max: floatPtr(0.01), Severity: "critical"},
		},
	}}
	saveObs(t, e, "p", conns, envs)

	v, err := e.Investigate("p", "staging")
	if err != nil {
		t.Fatal(err)
	}
	if v.Verdict != "degraded" {
		t.Fatalf("verdict = %s, findings = %+v", v.Verdict, v.Findings)
	}
	if len(v.Evidence) != 3 {
		t.Fatalf("evidence = %d", len(v.Evidence))
	}
	breached := false
	for _, f := range v.Findings {
		if f.Check == "errors" && f.Status == "breach" {
			breached = true
		}
	}
	if !breached {
		t.Fatalf("missing error breach: %+v", v.Findings)
	}
	for _, ev := range v.Evidence {
		if ev.QueryHash == "" || ev.From == "" || ev.To == "" {
			t.Fatalf("incomplete evidence: %+v", ev)
		}
	}
	if _, err = e.IncidentByID(v.ID); err != nil {
		t.Fatal(err)
	}
	list, err := e.Incidents("p")
	if err != nil || len(list) != 1 {
		t.Fatalf("incidents = %d, %v", len(list), err)
	}
}

func TestElasticLogs(t *testing.T) {
	e := engine(t)
	var sawSize bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/":
			_, _ = w.Write([]byte(`{"version":{"number":"8.13.0"}}`))
		case strings.HasSuffix(r.URL.Path, "/_count"):
			_, _ = w.Write([]byte(`{"count":2}`))
		case strings.HasSuffix(r.URL.Path, "/_search"):
			var body struct {
				Size  int `json:"size"`
				Query any `json:"query"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode search: %v", err)
				return
			}
			sawSize = body.Size <= 100 && body.Size > 0
			if body.Query == nil {
				t.Error("missing time filter")
			}
			_, _ = w.Write([]byte(`{"hits":{"hits":[
				{"_source":{"@timestamp":"2026-12-06T03:00:00Z","level":"error","service":"checkout","message":"upstream timeout after 1200ms id 550e8400-e29b-41d4-a716-446655440000"}},
				{"_source":{"@timestamp":"2026-12-06T03:01:00Z","level":"error","service":"checkout","message":"upstream timeout after 2300ms id 550e8400-e29b-41d4-a716-446655440001"}}
			]}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	conns := []Connection{{
		ID: "es", Name: "ES", Kind: "elasticsearch", URL: server.URL,
		Elastic: &ElasticOptions{Index: "logs-*", TimeField: "@timestamp", MessageFields: []string{"message"}, LevelField: "level", Auth: "none"},
	}}
	envs := []EnvironmentObservation{{
		Name: "staging", Service: "checkout", WindowMinutes: 10,
		Checks: []Check{{
			ID: "logs", Title: "错误日志", Kind: "log", Connection: "es", Severity: "info",
			Query: `{"bool":{"filter":[{"term":{"service":"$service"}},{"terms":{"level":["error","fatal"]}}]}}`,
		}},
	}}
	saveObs(t, e, "p", conns, envs)
	v, err := e.Investigate("p", "staging")
	if err != nil {
		t.Fatal(err)
	}
	if !sawSize {
		t.Fatal("search size not bounded")
	}
	if v.Verdict != "healthy" {
		t.Fatalf("verdict = %s, findings = %+v", v.Verdict, v.Findings)
	}
	if len(v.Evidence) != 1 || v.Evidence[0].Samples != 2 || len(v.Evidence[0].Signatures) == 0 {
		t.Fatalf("unexpected evidence: %+v", v.Evidence)
	}
	if !strings.Contains(v.Evidence[0].Preview, "timeout") {
		t.Fatalf("preview = %q", v.Evidence[0].Preview)
	}
}

func TestInvestigateUnknownWhenSourceFails(t *testing.T) {
	e := engine(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/health":
			_, _ = w.Write([]byte(`{"database":"ok"}`))
		case "/api/annotations":
			_, _ = w.Write([]byte(`[]`))
		default:
			http.Error(w, "boom", http.StatusInternalServerError)
		}
	}))
	t.Cleanup(server.Close)
	conns := []Connection{{
		ID: "grafana", Name: "Grafana", Kind: "grafana", URL: server.URL,
		Grafana: &GrafanaOptions{Datasources: []GrafanaDatasource{{UID: "prom", Type: "prometheus"}}},
	}}
	envs := []EnvironmentObservation{{
		Name: "staging", Service: "checkout", WindowMinutes: 10,
		Checks: []Check{{
			ID: "errors", Title: "错误率", Kind: "metric", Connection: "grafana", Datasource: "prom",
			Query: "errors", Max: floatPtr(0.01), Severity: "critical",
		}},
	}}
	saveObs(t, e, "p", conns, envs)
	v, err := e.Investigate("p", "staging")
	if err != nil {
		t.Fatal(err)
	}
	if v.Verdict != "unknown" {
		t.Fatalf("verdict = %s, findings = %+v", v.Verdict, v.Findings)
	}
	if len(v.Findings) == 0 || v.Findings[0].Status != "unknown" {
		t.Fatalf("findings = %+v", v.Findings)
	}
}

func TestLogSignatureNormalizes(t *testing.T) {
	a := logSignature("2026-12-06T01:02:03Z request 123 failed id 550e8400-e29b-41d4-a716-446655440000 from 10.0.0.1")
	b := logSignature("2026-12-07T04:05:06Z request 456 failed id 550e8400-e29b-41d4-a716-446655440001 from 10.0.0.2")
	if a != b {
		t.Fatalf("signatures differ:\n%s\n%s", a, b)
	}
	if !strings.Contains(a, "<n>") {
		t.Fatalf("numbers not normalized: %s", a)
	}
}

func TestESQueryRejectsScript(t *testing.T) {
	env := Environment{Name: "staging", Service: "checkout", WindowMinutes: 5}
	if _, err := esUserQuery(`{"script":{"script":"return true"}}`, env, time.Now().Add(-time.Minute), time.Now()); err == nil {
		t.Fatal("expected script query to be rejected")
	}
	if _, err := esUserQuery(`{"term":{"service":"$service"}}`, env, time.Now().Add(-time.Minute), time.Now()); err != nil {
		t.Fatal(err)
	}
}

func TestLegacyQueriesBecomeChecks(t *testing.T) {
	env := Environment{
		Name: "staging", Service: "checkout", WindowMinutes: 5,
		CurrentDigestQuery: "digest", RequestCountQuery: "requests", ErrorRateQuery: "errors",
		LatencyQuery: "latency", SuccessQuery: "success",
		MinRequests: 1, MaxErrorRate: 0.1, MaxLatency: 1, MinSuccess: 0.9,
	}
	p := Platform{Loki: "https://loki.example.com", Environments: []Environment{env}}
	checks := effectiveChecks(p, env)
	if len(checks) != 6 {
		t.Fatalf("checks = %d", len(checks))
	}
	kinds := map[string]bool{}
	for _, c := range checks {
		kinds[c.Kind] = true
	}
	if !kinds["version"] || !kinds["metric"] || !kinds["log"] {
		t.Fatalf("kinds = %+v", kinds)
	}
	if got := effectiveConnections(p); len(got) != 1 || got[0].ID != "legacy-loki" {
		t.Fatalf("connections = %+v", got)
	}
}

func TestLegacyInvestigation(t *testing.T) {
	e := engine(t)
	digest := "sha256:" + strings.Repeat("c", 64)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/query":
			q := r.URL.Query().Get("query")
			value := "0"
			labels := map[string]string{}
			switch {
			case strings.Contains(q, "deployment_info"):
				value, labels["digest"] = "1", digest
			case strings.Contains(q, "requests"):
				value = "120"
			case strings.Contains(q, "errors"):
				value = "0.02"
			case strings.Contains(q, "latency"):
				value = "0.3"
			case strings.Contains(q, "success"):
				value = "0.99"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": map[string]any{"result": []any{map[string]any{"metric": labels, "value": []any{time.Now().Unix(), value}}}}})
		case "/loki/api/v1/query_range":
			_, _ = w.Write([]byte(`{"data":{"result":[{"stream":{"level":"error"},"values":[["1700000000000000000","upstream timeout id 1"]]}]}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	p := Platform{
		Prometheus: server.URL, Loki: server.URL,
		Environments: []Environment{{
			Name: "staging", Service: "checkout", WindowMinutes: 10,
			CurrentDigestQuery: "deployment_info", RequestCountQuery: "requests", ErrorRateQuery: "errors",
			LatencyQuery: "latency", SuccessQuery: "success",
			MinRequests: 50, MaxErrorRate: 0.01, MaxLatency: 0.5, MinSuccess: 0.99,
		}},
	}
	if err := e.SavePlatform("p", p); err != nil {
		t.Fatal(err)
	}
	v, err := e.Investigate("p", "staging")
	if err != nil {
		t.Fatal(err)
	}
	if v.Verdict != "degraded" {
		t.Fatalf("verdict = %s, findings = %+v", v.Verdict, v.Findings)
	}
	if len(v.Evidence) != 6 {
		t.Fatalf("evidence = %d", len(v.Evidence))
	}
	if v.Evidence[0].QueryHash == "" {
		t.Fatal("legacy checks not normalized")
	}
}

func TestSaveObservabilityPreservesDeployTarget(t *testing.T) {
	e := engine(t)
	conns := []Connection{{
		ID: "grafana", Name: "Grafana", Kind: "grafana", URL: "http://127.0.0.1:1",
		Grafana: &GrafanaOptions{Datasources: []GrafanaDatasource{{UID: "prom", Type: "prometheus"}}},
	}}
	base := Platform{
		Connections: conns,
		Environments: []Environment{{
			Name: "prod", Service: "checkout", WindowMinutes: 10,
			Namespace: "shop", WorkloadKind: "Deployment", Workload: "checkout", Container: "checkout",
			Checks: []Check{{ID: "requests", Title: "请求数", Kind: "metric", Connection: "grafana", Datasource: "prom", Query: "requests", Min: floatPtr(1), Severity: "warn"}},
		}},
	}
	if err := e.SavePlatform("p", base); err != nil {
		t.Fatal(err)
	}
	if err := e.SaveObservability("p", ObservabilityInput{
		Connections: conns,
		Environments: []EnvironmentObservation{{
			Name: "prod", Service: "checkout", WindowMinutes: 15,
			Checks: []Check{
				{ID: "requests", Title: "请求数", Kind: "metric", Connection: "grafana", Datasource: "prom", Query: "requests", Min: floatPtr(1), Severity: "warn"},
				{ID: "logs", Title: "错误日志", Kind: "log", Connection: "grafana", Datasource: "loki", Query: `{service="$service"}`, Severity: "info"},
			},
		}},
	}); err == nil {
		// loki 数据源未登记，保存应失败；下面用已登记的数据源重试。
	} else if !strings.Contains(err.Error(), "数据源") {
		t.Fatal(err)
	}
	conns[0].Grafana.Datasources = append(conns[0].Grafana.Datasources, GrafanaDatasource{UID: "loki", Type: "loki"})
	if err := e.SaveObservability("p", ObservabilityInput{
		Connections: conns,
		Environments: []EnvironmentObservation{{
			Name: "prod", Service: "checkout", WindowMinutes: 15,
			Checks: []Check{
				{ID: "requests", Title: "请求数", Kind: "metric", Connection: "grafana", Datasource: "prom", Query: "requests", Min: floatPtr(1), Severity: "warn"},
				{ID: "logs", Title: "错误日志", Kind: "log", Connection: "grafana", Datasource: "loki", Query: `{service="$service"}`, Severity: "info"},
			},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	p, err := e.Platform("p")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Environments) != 1 || p.Environments[0].Namespace != "shop" || p.Environments[0].Workload != "checkout" || p.Environments[0].WindowMinutes != 15 {
		t.Fatalf("deploy target lost: %+v", p.Environments)
	}
}

func TestTestConnectionConfig(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"version":{"number":"8.13.0"}}`))
	}))
	t.Cleanup(server.Close)
	e := engine(t)
	if err := e.TestConnectionConfig(Connection{ID: "es", Name: "ES", Kind: "elasticsearch", URL: server.URL, Elastic: &ElasticOptions{Index: "logs-*"}}); err != nil {
		t.Fatal(err)
	}
	if err := e.TestConnectionConfig(Connection{ID: "bad", Name: "Bad", Kind: "elasticsearch", URL: "http://example.com", Elastic: &ElasticOptions{Index: "logs-*"}}); err == nil {
		t.Fatal("remote HTTP should be rejected")
	}
}
