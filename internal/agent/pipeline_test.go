package agent

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"devops-agent/internal/credential"
)

func httpPipelineFixture(e *Engine) (*PipelineDefinition, func(PipelineConfig) error, func(string) error) {
	d := PipelineDefinition{Name: "demo", Kind: "http"}
	save := func(c PipelineConfig) error {
		d.HTTP = c
		_, err := e.SaveDefinition("A", d)
		if err == nil {
			items, readErr := e.Pipelines("A")
			if readErr != nil {
				return readErr
			}
			d = items[0]
		}
		return err
	}
	dispatch := func(branch string) error { _, err := e.RunPipeline("A", d.ID, d.Revision, branch, nil); return err }
	return &d, save, dispatch
}

func TestPipelineConnection(t *testing.T) {
	e := engine(t)
	d, save, dispatch := httpPipelineFixture(e)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			w.WriteHeader(401)
			return
		}
		switch r.Method + " " + r.URL.RequestURI() {
		case "POST /trigger":
			var v map[string]string
			if json.NewDecoder(r.Body).Decode(&v) != nil || v["branch"] != "feature/demo" {
				t.Error("missing branch")
			}
			w.WriteHeader(202)
		case "GET /history?limit=10":
			fmt.Fprint(w, `{"data":{"list":[{"name":"demo","status":"running"}]}}`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer s.Close()
	c := PipelineConfig{TriggerURL: s.URL + "/trigger", Token: "test-token"}
	if save(c) == nil {
		t.Fatal("accepted missing history")
	}
	c.HistoryURL = s.URL + "/history?limit=10"
	if err := save(c); err != nil {
		t.Fatal(err)
	}
	if err := dispatch("feature/demo"); err != nil {
		t.Fatal(err)
	}
	result, err := e.PipelineRuns("A", d.ID, d.Revision)
	rows, _ := result.([]map[string]any)
	if err != nil || len(rows) != 1 || rows[0]["status"] != "running" {
		t.Fatal(rows, err)
	}
	if _, err = e.PipelineRuns("B", d.ID, d.Revision); err == nil {
		t.Fatal("cross-project connection")
	}
}

func TestPipelineMappingAndFailures(t *testing.T) {
	e := engine(t)
	d, save, dispatch := httpPipelineFixture(e)
	const branch = "feature/\"quoted"
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-CI") != "private" {
			t.Error("header absent")
		}
		switch r.URL.Path {
		case "/bad":
			fmt.Fprint(w, `{"success":false,"message":"private"}`)
		case "/code":
			fmt.Fprint(w, `{"code":500}`)
		case "/trigger":
			var obj map[string]string
			if json.NewDecoder(r.Body).Decode(&obj) != nil || obj["ref"] != branch {
				t.Error(obj)
			}
			fmt.Fprint(w, `{"result":{"ok":true}}`)
		default:
			fmt.Fprint(w, `{"result":{"rows":[{"build":{"phase":1}}]}}`)
		}
	}))
	defer s.Close()
	c := PipelineConfig{Headers: `{"X-CI":"private"}`, HistoryURL: s.URL, Body: `{"ref":"{{branch}}"}`, ListPath: "result.rows", StatusPath: "build.phase", StatusMap: `{"1":"running"}`}
	for _, path := range []string{"/bad", "/code"} {
		c.TriggerURL = s.URL + path
		if err := save(c); err != nil {
			t.Fatal(err)
		}
		if err := dispatch(branch); err == nil || strings.Contains(err.Error(), "private") {
			t.Fatal(err)
		}
	}
	c.TriggerURL = s.URL + "/trigger"
	c.SuccessPath = "result.ok"
	c.SuccessValue = "true"
	if err := save(c); err != nil {
		t.Fatal(err)
	}
	if err := dispatch(branch); err != nil {
		t.Fatal(err)
	}
	result, err := e.PipelineRuns("A", d.ID, d.Revision)
	rows, _ := result.([]map[string]any)
	if err != nil || len(rows) != 1 || rows[0]["status"] != "running" {
		t.Fatal(rows, err)
	}
	c.Headers = `{"X-CI":"bad\nvalue"}`
	if save(c) == nil {
		t.Fatal("accepted malformed header")
	}
}

func TestPipelineCatalogMigrationAndWebhook(t *testing.T) {
	e := engine(t)
	calls := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var body map[string]string
		if r.Method != "POST" || r.URL.Path != "/start" || json.NewDecoder(r.Body).Decode(&body) != nil || body["target"] != "prod\"{{branch}}" || body["ref"] != "feature/x" {
			t.Error(body)
		}
		w.WriteHeader(202)
	}))
	defer s.Close()
	legacy := PipelineConfig{TriggerURL: s.URL, HistoryURL: s.URL + "/list", Token: "old"}
	if err := credential.WritePrivateJSON(e.pipelineFile("A"), legacy); err != nil {
		t.Fatal(err)
	}
	d := PipelineDefinition{Kind: "http", Name: "Deploy", Inputs: map[string]string{"ENV": "test"}, HTTP: PipelineConfig{WebhookOnly: true, TriggerURL: s.URL + "/start", Body: `{"target":"{{ENV}}","ref":"{{branch}}"}`}}
	if _, err := e.CheckPipeline("A", d); err != nil || calls != 0 {
		t.Fatal(err, calls)
	}
	key, err := e.SaveDefinition("A", d)
	if err != nil {
		t.Fatal(err)
	}
	items, err := e.Pipelines("A")
	if err != nil || len(items) != 2 || items[0].HTTP.Token != "old" || items[1].ID != key {
		t.Fatal(err)
	}
	if _, err = e.SaveDefinition("A", d); err == nil {
		t.Fatal("duplicate name")
	}
	rev := items[1].Revision
	if _, err = e.PipelineRuns("A", key, rev); err == nil {
		t.Fatal("webhook history")
	}
	if _, err = e.RunPipeline("A", key, rev, "feature/x", map[string]string{"ENV": "prod\"{{branch}}"}); err != nil || calls != 1 {
		t.Fatal(err, calls)
	}
	if _, err = e.SaveDefinition("A", items[1]); err != nil {
		t.Fatal(err)
	}
	if _, err = e.RunPipeline("A", key, rev, "main", nil); err == nil {
		t.Fatal("stale dispatch")
	}
	if err = e.DeletePipeline("A", key, rev); err == nil {
		t.Fatal("stale deletion")
	}
	items, _ = e.Pipelines("A")
	for _, item := range items {
		if err = e.DeletePipeline("A", item.ID, item.Revision); err != nil {
			t.Fatal(err)
		}
	}
	items, err = e.Pipelines("A")
	if err != nil || len(items) != 0 {
		t.Fatal(err)
	}
}

func TestPipelineProjectCI(t *testing.T) {
	e := engine(t)
	orig := http.DefaultTransport
	defer func() { http.DefaultTransport = orig }()
	sent := 0
	http.DefaultTransport = transportFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/crumbIssuer/api/json":
			return jenkinsJSON(r, 404, nil), nil
		case "/job/team/job/release/buildWithParameters":
			if r.URL.Query().Get("REF") != "dev" || r.URL.Query().Get("ENV") != "test" {
				t.Fatal(r.URL)
			}
			sent++
			res := jenkinsJSON(r, 201, nil)
			res.Header.Set("Location", "https://ci.example/queue/item/22/")
			return res, nil
		case "/job/team/job/release/api/json":
			return jenkinsJSON(r, 200, map[string]any{"builds": []any{}}), nil
		case "/repos/team/app/actions/workflows/release.yml/dispatches":
			sent++
			return jenkinsJSON(r, 204, nil), nil
		default:
			return nil, fmt.Errorf("unexpected path %s", r.URL.Path)
		}
	})
	p := Platform{CI: CIConfig{Provider: "jenkins", URL: "https://ci.example", Job: "team/build"}}
	if err := e.SavePlatform("A", p); err != nil {
		t.Fatal(err)
	}
	d := PipelineDefinition{Name: "release", Kind: "jenkins", Target: "team/release", BranchParam: "REF", Source: p.CI.URL, Inputs: map[string]string{"ENV": "test"}}
	key, err := e.SaveDefinition("A", d)
	if err != nil {
		t.Fatal(err)
	}
	items, _ := e.Pipelines("A")
	rev := items[0].Revision
	if _, err = e.PipelineRuns("A", key, rev); err != nil {
		t.Fatal(err)
	}
	if location, err := e.RunPipeline("A", key, rev, "dev", nil); err != nil || !strings.HasSuffix(location, "/22/") {
		t.Fatal(location, err)
	}
	original, _ := e.Platform("A")
	if original.CI.Job != "team/build" {
		t.Fatal("CI overwritten")
	}
	p = Platform{Repository: "team/app", CI: CIConfig{Provider: "github", Workflow: "build.yml"}}
	if err = e.SavePlatform("A", p); err != nil {
		t.Fatal(err)
	}
	if _, err = e.RunPipeline("A", key, rev, "dev", nil); err == nil {
		t.Fatal("unexpected CI switch")
	}
	key, err = e.SaveDefinition("A", PipelineDefinition{Name: "GitHub", Kind: "github", Target: "release.yml", Source: p.Repository})
	if err != nil {
		t.Fatal(err)
	}
	items, _ = e.Pipelines("A")
	if _, err = e.RunPipeline("A", key, items[1].Revision, "main", nil); err != nil || sent != 2 {
		t.Fatal(err, sent)
	}
}
