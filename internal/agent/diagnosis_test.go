package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type diagnosisTransport http.HandlerFunc

func (h diagnosisTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	h(w, r)
	return w.Result(), nil
}

func TestDiagnosisLoop(t *testing.T) {
	e := engine(t)
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	replies := []string{
		`{"Service":"orders","Environment":"test","Minutes":30}`,
		`{"Source":"source-0","Metric":"queue_depth","Operation":"max"}`,
		`{"Source":"source-0","Metric":"unknown","Operation":"sum"}`,
		"队列积压",
	}
	calls := 0
	var cancelAt int
	var cancel context.CancelFunc
	http.DefaultTransport = diagnosisTransport(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Host == "model.example":
			if cancelAt > 0 && calls+1 == cancelAt {
				calls++
				cancel()
				if r.Context().Err() == nil {
					t.Fatal("diagnosis cancellation did not reach model request")
				}
				return
			}
			b, _ := io.ReadAll(r.Body)
			if strings.Contains(string(b), "private-key") || strings.Contains(string(b), "metrics.example") {
				t.Error("leaked connection")
			}
			if calls >= len(replies) {
				t.Fatal("unexpected model call")
			}
			if calls >= 2 && !strings.Contains(string(b), "max queue_depth") {
				t.Error("missing follow-up result")
			}
			json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": replies[calls]}}}})
			calls++
		case strings.HasSuffix(r.URL.Path, "/labels"):
			io.WriteString(w, `{"status":"success","data":["service","env"]}`)
		case strings.HasSuffix(r.URL.Path, "/__name__/values"):
			io.WriteString(w, `{"status":"success","data":["up","queue_depth"]}`)
		case strings.HasSuffix(r.URL.Path, "/values"):
			io.WriteString(w, `{"status":"success","data":[]}`)
		case r.URL.Path == "/api/v1/query":
			q := r.URL.Query().Get("query")
			if !strings.Contains(q, `service="orders",env="prod"`) || strings.Contains(q, "unknown") {
				t.Error("unexpected query", q)
			}
			io.WriteString(w, `{"status":"success","data":{"result":[{"value":[1,"1"]}]}}`)
		default:
			t.Error("unexpected request", r.URL)
		}
	})
	if err := e.SaveModelSettings(Settings{Endpoint: "https://model.example", Model: "fixture"}, "", false); err != nil {
		t.Fatal(err)
	}
	saveObs(t, e, "p", []Connection{{ID: "metrics", Kind: "prometheus", URL: "https://metrics.example", Token: "private-key"}}, nil)
	p, _ := e.Platform("p")
	req := QuickRequest{Auto: true, Revision: p.Revision, Question: "orders 积压", Scope: InvestigationScope{Environment: "prod"}}
	v, err := e.QuickInvestigate("p", req)
	if err != nil || len(v.Evidence) != 2 || v.Evidence[1].Baseline != "1" || calls != 4 || v.Analysis != "队列积压" || v.Verdict == "healthy" {
		t.Fatalf("%+v %v calls=%d", v, err, calls)
	}
	history, _ := e.Incidents("p")
	if len(history) != 1 || history[0].Analysis != v.Analysis {
		t.Fatal(history)
	}
	calls = 0
	replies[3] = " "
	partial, err := e.QuickInvestigate("p", req)
	if err != nil || partial.Analysis != "" || len(partial.Evidence) != 2 || !strings.Contains(strings.Join(partial.NextChecks, " "), "分析失败") {
		t.Fatalf("analysis failure lost evidence: %+v %v", partial, err)
	}
	saved, err := e.IncidentByID(partial.ID)
	if err != nil || len(saved.Evidence) != 2 {
		t.Fatal(saved, err)
	}
	// Cancel during scope extraction, follow-up planning and final analysis.
	for _, stage := range []int{1, 2, 4} {
		var ctx context.Context
		ctx, cancel = context.WithCancel(context.Background())
		calls, cancelAt = 0, stage
		partial, err := e.diagnose(ctx, "p", req)
		cancel()
		if calls != stage {
			t.Fatalf("stage %d made %d calls", stage, calls)
		}
		if stage == 1 {
			if err != context.Canceled {
				t.Fatalf("scope cancellation: %v", err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		saved, err := e.IncidentByID(partial.ID)
		if err != nil || len(saved.Evidence) != stage/2 || !strings.Contains(strings.Join(saved.NextChecks, " "), "已取消") {
			t.Fatalf("stage %d lost evidence: %+v %v", stage, saved, err)
		}
	}
	req.Revision = "stale"
	if _, err = e.QuickInvestigate("p", req); err != errPlatformChanged {
		t.Fatal(err)
	}
}

func TestDiagnosisLogs(t *testing.T) {
	for _, kind := range []string{"loki", "elasticsearch"} {
		d := diagnosticSource{Key: "logs", source: ObservationSource{Kind: kind, Service: "app", Environment: "env", Message: "message"}}
		env := Environment{Name: "prod", Service: "orders"}
		a := followUp{Source: "logs", Keyword: "Timeout"}
		c, err := d.compile(a, env)
		if err != nil || !strings.Contains(c.Query, "orders") || !strings.Contains(c.Query, "prod") || !strings.Contains(c.Query, "Timeout") || kind == "elasticsearch" && !json.Valid([]byte(c.Query)) {
			t.Fatal(c, err)
		}
		a.Keyword = `" |~ ".*`
		if _, err = d.compile(a, env); err == nil {
			t.Fatal("accepted expression")
		}
	}
}
