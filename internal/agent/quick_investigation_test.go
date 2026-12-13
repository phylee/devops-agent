package agent

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSmartInvestigation(t *testing.T) {
	e := engine(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if r.Header.Get("Authorization") != "Bearer private-test-key" {
			t.Error("missing bearer")
		}
		if strings.HasPrefix(path, "/loki/") && r.Header.Get("X-Scope-OrgID") != "team" {
			http.Error(w, "tenant missing", 403)
			return
		}
		switch {
		case path == "/api/datasources":
			fmt.Fprint(w, `[{"uid":"metrics","type":"prometheus","name":"metrics","url":"http://private.example"},{"uid":"ignored","type":"sql"}]`)
		case strings.HasSuffix(path, "/labels"):
			fmt.Fprint(w, `{"status":"success","data":["service","env","code","job","instance","namespace"]}`)
		case strings.HasSuffix(path, "/__name__/values"):
			fmt.Fprint(w, `{"status":"success","data":["up","http_requests_total","http_request_duration_seconds_bucket"]}`)
		case strings.HasSuffix(path, "/values"):
			fmt.Fprint(w, `{"status":"success","data":["orders"]}`)
		case path == "/api/v1/query" || path == "/loki/api/v1/query_range":
			q := r.URL.Query().Get("query")
			if !strings.Contains(q, `service="orders",env="prod"`) {
				t.Error("wrong scope", q)
			}
			if path == "/api/v1/query" {
				fmt.Fprint(w, `{"status":"success","data":{"result":[{"value":[1,"1"]}]}}`)
			} else {
				fmt.Fprint(w, `{"status":"success","data":{"result":[{"values":[["1000000000","ERROR token=do-not-log private-test-key"]]}]}}`)
			}
		default:
			t.Error("unexpected endpoint", path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	prom := Connection{ID: "metrics", URL: server.URL, Token: "private-test-key", Kind: "prometheus"}
	loki := Connection{ID: "logs", URL: server.URL, Token: prom.Token, Kind: "loki"}
	g := Connection{ID: "dash", URL: server.URL, Token: prom.Token, Kind: "grafana", Grafana: &GrafanaOptions{}}
	d, err := e.DiscoverObservation(g)
	if err != nil || len(d.Sources) != 1 || d.Sources[0].UID != "metrics" || d.Sources[0].Values["job"][0] != "orders" {
		t.Fatalf("discovery: %+v %v", d, err)
	}
	if _, err = e.DiscoverObservation(loki); err == nil {
		t.Fatal("tenant required")
	}
	saveObs(t, e, "p", []Connection{prom, loki}, nil)
	p, _ := e.Platform("p")
	model := newFake(t, `{"Service":"orders","Environment":"prod","Minutes":30}`, "检查错误日志")
	if err = e.SaveModelSettings(Settings{Endpoint: model.server.URL, Model: "fixture"}, "", false); err != nil {
		t.Fatal(err)
	}
	scope, err := e.SuggestScope("生产 orders 最近 30 分钟 500")
	if err != nil || scope.Service != "orders" {
		t.Fatal(scope, err)
	}
	req := QuickRequest{Revision: p.Revision, Question: "500", Scope: scope, Sources: []SourceChoice{{Connection: "metrics", Service: "service", Environment: "env"}, {Connection: "logs", Tenant: "team", Service: "service", Environment: "env"}}}
	if err = put(e.db, "release", "r", Release{ID: "r", Project: "p", Environment: "prod", Started: time.Now().Add(-time.Minute).Format(time.RFC3339), SourceRun: "build-42"}); err != nil {
		t.Fatal(err)
	}
	v, err := e.QuickInvestigate("p", req)
	if err != nil || len(v.Evidence) != 5 || len(v.Timeline) != 1 || !strings.Contains(v.Timeline[0].Title, "build-42") || v.Evidence[0].Baseline != "1" {
		t.Fatalf("%+v %v", v, err)
	}
	if len(model.requests()) != 1 {
		t.Fatal("unexpected model call")
	}
	if _, err = e.AnalyzeIncident("other", v.ID); err == nil {
		t.Fatal("cross-project analysis")
	}
	if _, err = e.AnalyzeIncident("p", v.ID); err != nil {
		t.Fatal(err)
	}
	record, _ := e.IncidentByID(v.ID)
	data, _ := json.Marshal(record)
	if record.Analysis == "" {
		t.Fatal("no saved analysis")
	}
	for _, s := range []string{string(data), strings.Join(model.requests(), "\n")} {
		if strings.Contains(s, "private-test-key") || strings.Contains(s, "do-not-log") {
			t.Fatal("leaked credential")
		}
	}
	current, _ := e.Platform("p")
	if current.Revision != p.Revision || len(current.Environments) > 0 {
		t.Fatal("mutated project")
	}
	req.Sources[0].Service = `x"} or up`
	if _, err = e.QuickInvestigate("p", req); err == nil {
		t.Fatal("accepted invalid label")
	}
	req.Revision = "stale"
	if _, err = e.QuickInvestigate("p", req); err != errPlatformChanged {
		t.Fatal(err)
	}
}

func TestQuickElasticIndex(t *testing.T) {
	e := engine(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "ApiKey example" {
			t.Error("missing api key")
		}
		switch r.URL.Path {
		case "/_mapping":
			fmt.Fprint(w, `{"app-01":{"mappings":{"properties":{"time":{"type":"date"},"msg":{"type":"text"},"service":{"properties":{"name":{"type":"keyword"},"environment":{"type":"keyword"}}}}}}}`)
		case "/app-01/_search", "/app-01/_count":
			b, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(b), `"service.name":"orders"`) || !strings.Contains(string(b), `"service.environment":"prod"`) {
				t.Error(string(b))
			}
			fmt.Fprint(w, `{"hits":{"hits":[]},"count":0}`)
		default:
			t.Error("unexpected path", r.URL.Path)
		}
	}))
	defer server.Close()
	c := Connection{ID: "es", URL: server.URL, Kind: "elasticsearch", Token: "example", Elastic: &ElasticOptions{Index: "logs-*"}}
	saveObs(t, e, "p", []Connection{c}, nil)
	p, _ := e.Platform("p")
	req := QuickRequest{Revision: p.Revision, Scope: InvestigationScope{Service: "orders", Environment: "prod", Minutes: 10}, Sources: []SourceChoice{{Connection: "es", Index: "app-01", Service: "service.name", Environment: "service.environment"}}}
	v, err := e.QuickInvestigate("p", req)
	if err != nil || v.Verdict != "unknown" || v.Evidence[0].Status != "empty" {
		t.Fatal(v, err)
	}
	req.Sources[0].Index = "*"
	if _, err = e.QuickInvestigate("p", req); err == nil {
		t.Fatal("accepted wildcard")
	}
}
