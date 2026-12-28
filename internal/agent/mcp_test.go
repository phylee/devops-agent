package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"devops-agent/internal/identity"
	"devops-agent/internal/workspace"
)

func testServer() *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	mcp.AddTool(s, &mcp.Tool{Name: "status", Description: "service status"}, func(ctx context.Context, r *mcp.CallToolRequest, a struct{}) (*mcp.CallToolResult, struct{}, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "healthy"}}}, struct{}{}, nil
	})
	return s
}
func TestStdioHelper(t *testing.T) {
	if os.Getenv("DEVOPS_MCP_HELPER") != "1" {
		return
	}
	// 设置了期望值时，敏感环境变量必须由客户端从凭据文件注入。
	if want := os.Getenv("DEVOPS_MCP_HELPER_TOKEN"); want != "" && os.Getenv("HELPER_TOKEN") != want {
		os.Exit(3)
	}
	if err := testServer().Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}
func TestMCPTransportsAndRevocation(t *testing.T) {
	e := engine(t)
	ctx, c := context.WithTimeout(context.Background(), 20*time.Second)
	defer c()
	httpServer := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return testServer() }, nil))
	defer httpServer.Close()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, server := range []Server{{Name: "http", Transport: "http", URL: httpServer.URL}, {Name: "stdio", Transport: "stdio", Command: exe, Args: []string{"-test.run=^TestStdioHelper$"}, Env: map[string]string{"DEVOPS_MCP_HELPER": "1"}}} {
		s, err := e.SaveServer(server)
		if err != nil {
			t.Fatal(err)
		}
		if err = e.Connect(s.ID); err != nil {
			t.Fatal(err)
		}
		if err = e.Allow("repo", s.ID, "status", true); err != nil {
			t.Fatal(err)
		}
		gs, _ := e.Grants("repo")
		task := Task{Request: Request{Project: "repo"}, ID: identity.NewID(), Tools: gs}
		if err = e.save(&task, "start"); err != nil {
			t.Fatal(err)
		}
		out, err := e.CallTask(ctx, task.ID, s.ID, "status", nil)
		if err != nil || !strings.Contains(out, "healthy") {
			t.Fatalf("%s %v", out, err)
		}
		if err = e.Allow("repo", s.ID, "status", false); err != nil {
			t.Fatal(err)
		}
		if _, err = e.CallTask(ctx, task.ID, s.ID, "status", nil); err == nil {
			t.Fatal("revocation ignored")
		}
		e.Disconnect(s.ID)
		if server.Transport == "http" {
			if err = e.Connect(s.ID); err != nil {
				t.Fatal(err)
			}
			e.Disconnect(s.ID)
		}
	}
}

// TestMCPRoundTripsDoNotHoldEngineLock 验证 MCP 的握手和工具调用都不占全局锁：
// 往返挂起期间，其他需要 e.mu 的操作仍然立即返回。
func TestMCPRoundTripsDoNotHoldEngineLock(t *testing.T) {
	e := engine(t)
	started := make(chan struct{}, 8)
	callGate := make(chan struct{})
	s := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	mcp.AddTool(s, &mcp.Tool{Name: "slow", Description: "blocks until released"}, func(ctx context.Context, r *mcp.CallToolRequest, a struct{}) (*mcp.CallToolResult, struct{}, error) {
		started <- struct{}{}
		select {
		case <-callGate:
		case <-ctx.Done():
			return nil, struct{}{}, ctx.Err()
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "done"}}}, struct{}{}, nil
	})
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, nil)
	// hold 非空时请求先通知测试再等放行，用来把连接卡在握手上。
	var mu sync.Mutex
	var hold func()
	hit := make(chan struct{}, 8)
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gate := hold
		mu.Unlock()
		if gate != nil {
			hit <- struct{}{}
			gate()
		}
		handler.ServeHTTP(w, r)
	}))
	defer httpServer.Close()
	srv, err := e.SaveServer(Server{Name: "slow", Transport: "http", URL: httpServer.URL})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Disconnect(srv.ID)

	// lockFree 在往返挂起期间执行需要 e.mu 的操作；超时先放行再报错，避免清理时死锁。
	lockFree := func(name string, unblock func(), fn func()) {
		t.Helper()
		done := make(chan struct{})
		go func() { defer close(done); fn() }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			unblock()
			<-done
			t.Fatalf("%s 被 MCP 往返占用的全局锁阻塞", name)
		}
	}

	connectGate := make(chan struct{})
	releaseConnect := sync.OnceFunc(func() { close(connectGate) })
	mu.Lock()
	hold = func() { <-connectGate }
	mu.Unlock()
	connecting := make(chan error, 1)
	go func() { connecting <- e.Connect(srv.ID) }()
	<-hit
	lockFree("连接期间读取服务器列表", releaseConnect, func() { e.Servers() })
	mu.Lock()
	hold = nil
	mu.Unlock()
	releaseConnect()
	if err = <-connecting; err != nil {
		t.Fatal(err)
	}
	if err = e.Allow("repo", srv.ID, "slow", true); err != nil {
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
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	called := make(chan error, 1)
	go func() {
		_, err := e.CallTask(ctx, task.ID, srv.ID, "slow", nil)
		called <- err
	}()
	<-started
	releaseCall := sync.OnceFunc(func() { close(callGate) })
	lockFree("调用期间读取服务器列表", releaseCall, func() { e.Servers() })
	lockFree("调用期间取消会话", releaseCall, func() { e.Cancel(task.ID) })
	lockFree("调用期间归档会话", releaseCall, func() { e.ArchiveTask("repo", task.ID, true) })
	releaseCall()
	if err = <-called; err != nil {
		t.Fatal(err)
	}
	views, err := e.Servers()
	if err != nil || len(views) != 1 || !views[0].Connected || len(views[0].Tools) != 1 {
		t.Fatalf("调用后的连接状态不对: %+v %v", views, err)
	}
}

func TestModelCallsProjectTool(t *testing.T) {
	e := engine(t)
	project, err := workspace.Inspect(fixture(t))
	if err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	server, err := e.SaveServer(Server{Name: "helper", Transport: "stdio", Command: exe, Args: []string{"-test.run=^TestStdioHelper$"}, Env: map[string]string{"DEVOPS_MCP_HELPER": "1"}})
	if err != nil {
		t.Fatal(err)
	}
	if err = e.Connect(server.ID); err != nil {
		t.Fatal(err)
	}
	defer e.Disconnect(server.ID)
	if err = e.Allow(project.Path, server.ID, "status", true); err != nil {
		t.Fatal(err)
	}
	bodies := make(chan string, 8)
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if bytes.Contains(body, []byte(`"tools":[`)) {
			http.Error(w, "tools not supported", 400)
			return
		}
		bodies <- string(body)
		var out map[string]any
		if bytes.Contains(body, []byte("healthy")) {
			out = map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": `{"reply":"used tool"}`}}}}
		} else {
			out = map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": `{"tool":{"server":"` + server.ID + `","tool":"status","arguments":{}}}`}}}}
		}
		json.NewEncoder(w).Encode(out)
	}))
	defer model.Close()
	if err = e.SaveModelSettings(Settings{Endpoint: model.URL, Model: "test"}, "", false); err != nil {
		t.Fatal(err)
	}
	k, err := e.Create(Request{Project: project.Path, Goal: "fix"})
	if err != nil {
		t.Fatal(err)
	}
	e.wg.Wait()
	task, err := e.Task(k)
	if err != nil || task.Status != "就绪" {
		t.Fatalf("%+v %v", task, err)
	}
	assistant := task.Messages[len(task.Messages)-1]
	if len(assistant.Steps) != 1 || assistant.Steps[0].Kind != "tool" || !strings.Contains(assistant.Steps[0].Output, "healthy") {
		t.Fatalf("tool step not recorded: %+v", assistant.Steps)
	}
	ev, _ := e.Events(k, 0)
	joined := ""
	for _, item := range ev {
		joined += item.Message + "\n"
	}
	if !strings.Contains(joined, "模型请求 MCP 工具") || !strings.Contains(joined, "healthy") {
		t.Fatalf("tool call not recorded: %s", joined)
	}
	first := ""
	second := ""
	select {
	case first = <-bodies:
	default:
	}
	select {
	case second = <-bodies:
	default:
	}
	if first == "" || second == "" {
		t.Fatalf("expected two model calls, got %d", len(bodies)+2)
	}
	if !strings.Contains(second, "healthy") {
		t.Fatal("tool result not fed back to model")
	}
}
