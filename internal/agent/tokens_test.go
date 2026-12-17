package agent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"devops-agent/internal/identity"
)

// storedRow 返回 SQLite 里某个对象的原始 JSON，用来确认凭据没有写进数据库。
func storedRow(t *testing.T, e *Engine, kind, id string) string {
	t.Helper()
	var raw string
	if err := e.db.QueryRow("SELECT data FROM objects WHERE kind=? AND id=?", kind, id).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestServerTokensStayOutOfDatabase(t *testing.T) {
	e := engine(t)
	const token, secret = "bearer-fixture-token", "env-fixture-token"
	seen := make(chan string, 16)
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return testServer() }, nil)
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case seen <- r.Header.Get("Authorization"):
		default:
		}
		if r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	defer httpServer.Close()

	s, err := e.SaveServer(Server{Name: "http", Transport: "http", URL: httpServer.URL, Token: token, Secrets: map[string]string{"API_KEY": secret}})
	if err != nil {
		t.Fatal(err)
	}
	if row := storedRow(t, e, "server", s.ID); strings.Contains(row, token) || strings.Contains(row, secret) {
		t.Fatalf("凭据写进了数据库: %s", row)
	}
	info, err := os.Stat(e.tokensPath())
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("凭据文件权限: %v %v", info, err)
	}
	raw, err := os.ReadFile(e.tokensPath())
	if err != nil || !strings.Contains(string(raw), token) || !strings.Contains(string(raw), secret) {
		t.Fatalf("凭据文件内容: %s %v", raw, err)
	}
	views, err := e.Servers()
	if err != nil || len(views) != 1 || views[0].Token != token || views[0].Secrets["API_KEY"] != secret {
		t.Fatalf("读取时没有回填凭据: %+v %v", views, err)
	}
	if err = e.Connect(s.ID); err != nil {
		t.Fatal(err)
	}
	defer e.Disconnect(s.ID)
	if got := <-seen; got != "Bearer "+token {
		t.Fatalf("连接没有带上 Token: %q", got)
	}
	if err = e.Allow("repo", s.ID, "status", true); err != nil {
		t.Fatal(err)
	}
	grants, err := e.Grants("repo")
	if err != nil {
		t.Fatal(err)
	}
	task := Task{Request: Request{Project: "repo"}, ID: identity.NewID(), Tools: grants}
	if err = e.save(&task, "start"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if out, err := e.CallTask(ctx, task.ID, s.ID, "status", nil); err != nil || !strings.Contains(out, "healthy") {
		t.Fatalf("%s %v", out, err)
	}
	// 轮换 Token 不改变版本摘要，已授权的工具继续可用；旧值从凭据文件里清除。
	rotated, err := e.SaveServer(Server{ID: s.ID, Name: "http", Transport: "http", URL: httpServer.URL, Token: "rotated-fixture-token", Secrets: map[string]string{"API_KEY": secret}})
	if err != nil || rotated.Version != s.Version {
		t.Fatalf("轮换 Token 改变了版本: %v %v", rotated.Version, err)
	}
	if raw, err = os.ReadFile(e.tokensPath()); err != nil || strings.Contains(string(raw), token) || !strings.Contains(string(raw), "rotated-fixture-token") {
		t.Fatalf("轮换后的凭据文件: %s %v", raw, err)
	}
	if err = e.RemoveServer(s.ID); err != nil {
		t.Fatal(err)
	}
	if raw, err = os.ReadFile(e.tokensPath()); err != nil || strings.Contains(string(raw), "rotated-fixture-token") || strings.Contains(string(raw), secret) {
		t.Fatalf("移除服务后凭据没有清理: %s %v", raw, err)
	}
}

func TestStdioServerGetsSecretsFromTokens(t *testing.T) {
	e := engine(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	base := Server{Name: "stdio", Transport: "stdio", Command: exe, Args: []string{"-test.run=^TestStdioHelper$"}, Env: map[string]string{"DEVOPS_MCP_HELPER": "1", "DEVOPS_MCP_HELPER_TOKEN": "env-fixture-token"}}
	missing, err := e.SaveServer(base)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Disconnect(missing.ID)
	if err = e.Connect(missing.ID); err == nil {
		t.Fatal("缺少敏感环境变量的连接被放行")
	}
	base.ID, base.Secrets = missing.ID, map[string]string{"HELPER_TOKEN": "env-fixture-token"}
	if _, err = e.SaveServer(base); err != nil {
		t.Fatal(err)
	}
	if err = e.Connect(missing.ID); err != nil {
		t.Fatal(err)
	}
}

func TestPlatformTokensStayOutOfDatabase(t *testing.T) {
	e := engine(t)
	env := Environment{Name: "staging", Service: "api", Ref: "main", BuildWorkflow: "team/repo", RequestCountQuery: "requests", WindowMinutes: 1, MinRequests: 1, MaxLatency: 1}
	p := Platform{
		Repository: "fixture/test", GitHubToken: "github-fixture-token", TelemetryToken: "telemetry-fixture-token",
		CI:           CIConfig{Provider: "github", Workflow: "build.yml"},
		Connections:  []Connection{{ID: "grafana", Name: "Grafana", Kind: "grafana", URL: "https://grafana.local", Token: "grafana-fixture-token", Grafana: &GrafanaOptions{OrgID: 1}}},
		Environments: []Environment{env},
	}
	if err := e.SavePlatform("github", p); err != nil {
		t.Fatal(err)
	}
	row := storedRow(t, e, "platform", "github")
	for _, secret := range []string{p.GitHubToken, p.TelemetryToken, p.Connections[0].Token} {
		if strings.Contains(row, secret) {
			t.Fatalf("凭据 %s 写进了数据库: %s", secret, row)
		}
	}
	got, err := e.Platform("github")
	if err != nil || got.GitHubToken != p.GitHubToken || got.TelemetryToken != p.TelemetryToken || len(got.Connections) != 1 || got.Connections[0].Token != p.Connections[0].Token {
		t.Fatalf("读取时没有回填凭据: %+v %v", got, err)
	}
	view, err := e.Observability("github")
	if err != nil || len(view.Connections) != 1 || view.Connections[0].Token != p.Connections[0].Token {
		t.Fatalf("观测连接没有回填凭据: %+v %v", view, err)
	}
	// 清空后保存，凭据文件里的旧值一并删除。
	p.GitHubToken, p.Connections[0].Token = "", ""
	if err = e.SavePlatform("github", p); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(e.tokensPath()); err != nil || strings.Contains(string(raw), "github-fixture-token") || strings.Contains(string(raw), "grafana-fixture-token") {
		t.Fatalf("清空后的凭据文件: %s %v", raw, err)
	}

	jenkins := Platform{CI: CIConfig{Provider: "jenkins", URL: "https://jenkins.local", Job: "team/repo", User: "bot", Token: "jenkins-fixture-token"}, Environments: []Environment{env}}
	if err = e.SavePlatform("jenkins", jenkins); err != nil {
		t.Fatal(err)
	}
	if row = storedRow(t, e, "platform", "jenkins"); strings.Contains(row, jenkins.CI.Token) {
		t.Fatalf("Jenkins Token 写进了数据库: %s", row)
	}
	if got, err = e.Platform("jenkins"); err != nil || got.CI.Token != jenkins.CI.Token {
		t.Fatalf("Jenkins Token 没有回填: %+v %v", got, err)
	}
	// 轮换 Token 不改变发布策略哈希，待审批的发布不会因此失效。
	before := jenkins.policyHash()
	jenkins.CI.Token = "rotated-fixture-token"
	if after := jenkins.policyHash(); before != after {
		t.Fatal("轮换 Token 改变了发布策略哈希")
	}
	if err = e.SavePlatform("bad", Platform{Repository: "fixture/test", GitHubToken: "bad\ntoken"}); err == nil {
		t.Fatal("带控制字符的凭据被接受")
	}
}
