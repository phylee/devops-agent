package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func engine(t *testing.T) *Engine {
	t.Helper()
	e, err := Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.Close)
	return e
}
func fixture(t *testing.T) string {
	t.Helper()
	p := t.TempDir()
	cmd := func(args ...string) {
		t.Helper()
		if _, err := git(context.Background(), p, nil, args...); err != nil {
			t.Fatal(err)
		}
	}
	cmd("init", "-q")
	if err := os.WriteFile(filepath.Join(p, "answer"), []byte("wrong\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd("add", "answer")
	cmd("-c", "user.name=Test", "-c", "user.email=test@localhost", "commit", "-qm", "base")
	if err := os.WriteFile(filepath.Join(p, "answer"), []byte("local draft\n"), 0600); err != nil {
		t.Fatal(err)
	}
	return p
}

// fakeModel 按顺序返回预置动作，并记录每次发给模型的请求体。
type fakeModel struct {
	mu      sync.Mutex
	replies []string
	bodies  []string
	server  *httptest.Server
}

func newFake(t *testing.T, replies ...string) *fakeModel {
	t.Helper()
	m := &fakeModel{replies: replies}
	m.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		m.mu.Lock()
		m.bodies = append(m.bodies, string(body))
		reply := `{"reply":"完成"}`
		if len(m.replies) > 0 {
			reply = m.replies[0]
			m.replies = m.replies[1:]
		}
		m.mu.Unlock()
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": reply}}}})
	}))
	t.Cleanup(m.server.Close)
	return m
}

func (m *fakeModel) push(replies ...string) {
	m.mu.Lock()
	m.replies = append(m.replies, replies...)
	m.mu.Unlock()
}

func (m *fakeModel) requests() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.bodies...)
}

func TestDirectEditingConversation(t *testing.T) {
	e := engine(t)
	p := fixture(t)
	if err := os.WriteFile(filepath.Join(p, ".env"), []byte("MARKER=credential-marker-4a82"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := git(context.Background(), p, nil, "add", "-f", ".env"); err != nil {
		t.Fatal(err)
	}
	if _, err := git(context.Background(), p, nil, "-c", "user.name=Fixture", "-c", "user.email=fixture@localhost", "commit", "-qm", "test credential boundary"); err != nil {
		t.Fatal(err)
	}
	model := newFake(t,
		`{"read":"answer"}`,
		`{"write":{"path":"answer","content":"correct\n"}}`,
		`{"reply":"修复了 answer"}`,
	)
	if err := e.SaveModelSettings(Settings{Endpoint: model.server.URL, Model: "fixture"}, "", false); err != nil {
		t.Fatal(err)
	}
	k, err := e.Create(Request{Project: p, Goal: "fix answer"})
	if err != nil {
		t.Fatal(err)
	}
	e.wg.Wait()
	task, err := e.Task(k)
	if err != nil || task.Status != "就绪" {
		t.Fatalf("%+v %v", task, err)
	}
	if len(task.Messages) != 2 || task.Messages[0].Role != "user" || task.Messages[1].Role != "assistant" {
		t.Fatalf("conversation: %+v", task.Messages)
	}
	if len(task.Messages[1].Files) != 1 || task.Messages[1].Files[0] != "answer" {
		t.Fatalf("changed files: %+v", task.Messages[1].Files)
	}
	if len(task.Messages[1].Steps) != 2 || task.Messages[1].Steps[0].Kind != "read" || task.Messages[1].Steps[1].Kind != "write" {
		t.Fatalf("execution steps: %+v", task.Messages[1].Steps)
	}
	readStep, writeStep := task.Messages[1].Steps[0], task.Messages[1].Steps[1]
	if readStep.Output == "" || writeStep.Output == "" || !strings.Contains(writeStep.Input, "correct") {
		t.Fatalf("step payloads not recorded: %+v", task.Messages[1].Steps)
	}
	b, _ := os.ReadFile(filepath.Join(p, "answer"))
	if string(b) != "correct\n" {
		t.Fatalf("local file not edited: %q", b)
	}
	body := strings.Join(model.requests(), "\n")
	for _, want := range []string{"fix answer", "local draft"} {
		if !strings.Contains(body, want) {
			t.Fatalf("model request missing %q", want)
		}
	}
	ev, _ := e.Events(k, 0)
	encoded, _ := json.Marshal(ev)
	if bytes.Contains(encoded, []byte("credential-marker-4a82")) {
		t.Fatal("credential recorded")
	}
}

func TestConversationKeepsContext(t *testing.T) {
	e := engine(t)
	p := fixture(t)
	model := newFake(t,
		`{"write":{"path":"answer","content":"correct\n"}}`,
		`{"reply":"修复了 answer"}`,
	)
	if err := e.SaveModelSettings(Settings{Endpoint: model.server.URL, Model: "fixture"}, "", false); err != nil {
		t.Fatal(err)
	}
	k, err := e.Create(Request{Project: p, Goal: "fix answer"})
	if err != nil {
		t.Fatal(err)
	}
	e.wg.Wait()
	model.push(
		`{"write":{"path":"answer","content":"done\n"}}`,
		`{"reply":"已改为 done"}`,
	)
	if err = e.Send(k, "把内容改成 done"); err != nil {
		t.Fatal(err)
	}
	e.wg.Wait()
	task, err := e.Task(k)
	if err != nil || task.Status != "就绪" || len(task.Messages) != 4 {
		t.Fatalf("%+v %v", task, err)
	}
	if task.Messages[1].Text != "修复了 answer" || task.Messages[2].Text != "把内容改成 done" || task.Messages[3].Text != "已改为 done" {
		t.Fatalf("messages: %+v", task.Messages)
	}
	b, _ := os.ReadFile(filepath.Join(p, "answer"))
	if string(b) != "done\n" {
		t.Fatalf("second turn not applied: %q", b)
	}
	requests := model.requests()
	last := requests[len(requests)-1]
	for _, want := range []string{"fix answer", "修复了 answer", "把内容改成 done"} {
		if !strings.Contains(last, want) {
			t.Fatalf("history missing %q in %s", want, last)
		}
	}
}

func TestVisibleStatusHidesSensitivePaths(t *testing.T) {
	got := visibleStatus(" M answer\n?? .env\n?? .ssh/id_rsa\n?? docs/new.md\n")
	if strings.Contains(got, ".env") || strings.Contains(got, ".ssh") || !strings.Contains(got, "answer") || !strings.Contains(got, "docs/new.md") {
		t.Fatalf("unexpected status filter: %q", got)
	}
}

func TestListHidesSensitiveNames(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("SECRET=1"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, ".ssh"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ok.txt"), []byte("ok"), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	items, err := listLocal(root, ".")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(items, "\n")
	if strings.Contains(joined, ".env") || strings.Contains(joined, ".ssh") || !strings.Contains(joined, "ok.txt") {
		t.Fatalf("sensitive names leaked: %v", items)
	}
}

func TestProjectTreeAndLastLineEdit(t *testing.T) {
	e := engine(t)
	p := fixture(t)
	if err := os.MkdirAll(filepath.Join(p, "docs"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p, "docs", "guide.md"), []byte("# Guide\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(p, "node_modules", "pkg"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p, "node_modules", "pkg", "index.js"), []byte("module.exports = 1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p, ".env"), []byte("SECRET=hidden-value"), 0600); err != nil {
		t.Fatal(err)
	}
	model := newFake(t,
		`{"tree":{"path":".","depth":2}}`,
		`{"reply":"项目包含 docs 文档和 answer 文件。"}`,
	)
	if err := e.SaveModelSettings(Settings{Endpoint: model.server.URL, Model: "test"}, "", false); err != nil {
		t.Fatal(err)
	}
	k, err := e.Create(Request{Project: p, Goal: "介绍下这个项目结构"})
	if err != nil {
		t.Fatal(err)
	}
	e.wg.Wait()
	task, err := e.Task(k)
	if err != nil || task.Status != "就绪" {
		t.Fatalf("%+v %v", task, err)
	}
	body := strings.Join(model.requests(), "\n")
	for _, want := range []string{"docs/", "guide.md", "answer"} {
		if !strings.Contains(body, want) {
			t.Fatalf("project tree missing %q: %s", want, body)
		}
	}
	for _, bad := range []string{"node_modules", "hidden-value", ".env"} {
		if strings.Contains(body, bad) {
			t.Fatalf("project tree leaked %q: %s", bad, body)
		}
	}

	model.push(
		`{"edit":{"path":"answer","line":-1,"replace":"final answer"}}`,
		`{"reply":"已改写 answer 的最后一行。"}`,
	)
	if err := e.Send(k, "改写下 answer 最后一行"); err != nil {
		t.Fatal(err)
	}
	e.wg.Wait()
	task, err = e.Task(k)
	if err != nil || task.Status != "就绪" || len(task.Messages) != 4 {
		t.Fatalf("%+v %v", task, err)
	}
	if got := task.Messages[3].Files; len(got) != 1 || got[0] != "answer" {
		t.Fatalf("changed files: %v", got)
	}
	b, err := os.ReadFile(filepath.Join(p, "answer"))
	if err != nil || string(b) != "final answer\n" {
		t.Fatalf("last line not rewritten: %q %v", b, err)
	}
	requests := model.requests()
	if !strings.Contains(requests[len(requests)-1], "项目包含 docs 文档和 answer 文件。") {
		t.Fatal("second turn lost conversation context")
	}
}

func TestPlainDirectoryProject(t *testing.T) {
	e := engine(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("plain draft\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Inspect(filepath.Join(dir, "notes.txt")); err == nil {
		t.Fatal("普通文件不应被当作项目目录")
	}
	project, err := Inspect(dir)
	if err != nil {
		t.Fatal(err)
	}
	if project.Git || project.Path != dir || len(project.Files) != 1 || project.Files[0] != "notes.txt" {
		t.Fatalf("plain directory inspect: %+v", project)
	}
	model := newFake(t,
		`{"read":"notes.txt"}`,
		`{"edit":{"path":"notes.txt","line":1,"replace":"plain answer"}}`,
		`{"search":"plain answer"}`,
		`{"reply":"已改成 plain answer。"}`,
	)
	if err := e.SaveModelSettings(Settings{Endpoint: model.server.URL, Model: "test"}, "", false); err != nil {
		t.Fatal(err)
	}
	k, err := e.Create(Request{Project: dir, Goal: "改一下 notes.txt"})
	if err != nil {
		t.Fatal(err)
	}
	e.wg.Wait()
	task, err := e.Task(k)
	if err != nil || task.Status != "就绪" || len(task.Messages) != 2 {
		t.Fatalf("%+v %v", task, err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "notes.txt"))
	if err != nil || string(b) != "plain answer\n" {
		t.Fatalf("plain directory not edited: %q %v", b, err)
	}
	body := strings.Join(model.requests(), "\n")
	if !strings.Contains(body, "版本控制: 无") || !strings.Contains(body, "notes.txt") {
		t.Fatalf("overview missing plain directory info: %s", body)
	}
	steps := task.Messages[1].Steps
	if len(steps) != 3 || !strings.Contains(steps[2].Output, "notes.txt:1:plain answer") {
		t.Fatalf("search fallback: %+v", steps)
	}
}

func TestProjectsConverseConcurrently(t *testing.T) {
	e := engine(t)
	a := fixture(t)
	b := fixture(t)
	release := make(chan struct{})
	var mu sync.Mutex
	started := 0
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		started++
		mu.Unlock()
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": `{"reply":"done"}`}}}})
	}))
	defer model.Close()
	if err := e.SaveModelSettings(Settings{Endpoint: model.URL, Model: "test"}, "", false); err != nil {
		t.Fatal(err)
	}
	ka, err := e.Create(Request{Project: a, Goal: "项目 A"})
	if err != nil {
		t.Fatal(err)
	}
	kb, err := e.Create(Request{Project: b, Goal: "项目 B"})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		mu.Lock()
		n := started
		mu.Unlock()
		if n >= 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("conversations are serialized, started=%d", n)
		}
		time.Sleep(20 * time.Millisecond)
	}
	close(release)
	e.wg.Wait()
	ta, err := e.Task(ka)
	if err != nil || ta.Status != "就绪" {
		t.Fatalf("project a: %+v %v", ta, err)
	}
	tb, err := e.Task(kb)
	if err != nil || tb.Status != "就绪" {
		t.Fatalf("project b: %+v %v", tb, err)
	}
	if ta.Project == tb.Project {
		t.Fatal("tasks share a project")
	}
}

func TestLiveStepsAppearWhileRunning(t *testing.T) {
	e := engine(t)
	p := fixture(t)
	release := make(chan struct{})
	var mu sync.Mutex
	calls := 0
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		n := calls
		calls++
		mu.Unlock()
		reply := `{"read":"answer"}`
		if n > 0 {
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
			reply = `{"reply":"读完了"}`
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": reply}}}})
	}))
	defer model.Close()
	if err := e.SaveModelSettings(Settings{Endpoint: model.URL, Model: "test"}, "", false); err != nil {
		t.Fatal(err)
	}
	k, err := e.Create(Request{Project: p, Goal: "读一下 answer"})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	var live Task
	for time.Now().Before(deadline) {
		live, err = e.Task(k)
		if err == nil && len(live.LiveSteps) == 1 && live.Status == "运行中" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(live.LiveSteps) != 1 || live.LiveSteps[0].Kind != "read" || live.LiveSteps[0].Target != "answer" || !strings.Contains(live.LiveSteps[0].Output, "local draft") {
		t.Fatalf("live step not visible while running: %+v %v", live, err)
	}
	close(release)
	e.wg.Wait()
	done, err := e.Task(k)
	if err != nil || len(done.LiveSteps) != 0 || len(done.Messages) != 2 || len(done.Messages[1].Steps) != 1 {
		t.Fatalf("final step handoff: %+v %v", done, err)
	}
	if got := done.Messages[1].Steps[0]; got.Output == "" || got.Input != "" {
		t.Fatalf("step result not persisted: %+v", got)
	}
}

func TestBudgetControlsTurnSteps(t *testing.T) {
	e := engine(t)
	p := fixture(t)
	model := newFake(t,
		`{"list":"."}`, `{"list":"."}`, `{"list":"."}`, `{"list":"."}`,
	)
	if err := e.SaveModelSettings(Settings{Endpoint: model.server.URL, Model: "test"}, "", false); err != nil {
		t.Fatal(err)
	}
	if err := e.SaveBudget(4); err != nil {
		t.Fatal(err)
	}
	k, err := e.Create(Request{Project: p, Goal: "看看目录"})
	if err != nil {
		t.Fatal(err)
	}
	e.wg.Wait()
	task, err := e.Task(k)
	if err != nil || task.Status != "就绪" || len(task.Messages) != 2 {
		t.Fatalf("%+v %v", task, err)
	}
	if !strings.Contains(task.Messages[1].Text, "4 次工具调用上限") {
		t.Fatalf("budget not applied: %q", task.Messages[1].Text)
	}
	if len(task.Messages[1].Steps) != 4 {
		t.Fatalf("expected 4 steps, got %d", len(task.Messages[1].Steps))
	}
}

func TestEditRejectsAmbiguousMatch(t *testing.T) {
	e := engine(t)
	p := fixture(t)
	if err := os.WriteFile(filepath.Join(p, "dup"), []byte("alpha\nbeta\nbeta\n"), 0600); err != nil {
		t.Fatal(err)
	}
	model := newFake(t,
		`{"edit":{"path":"dup","find":"beta","replace":"gamma"}}`,
		`{"reply":"无法唯一定位，未修改文件。"}`,
	)
	if err := e.SaveModelSettings(Settings{Endpoint: model.server.URL, Model: "test"}, "", false); err != nil {
		t.Fatal(err)
	}
	k, err := e.Create(Request{Project: p, Goal: "把 beta 改成 gamma"})
	if err != nil {
		t.Fatal(err)
	}
	e.wg.Wait()
	task, err := e.Task(k)
	if err != nil || task.Status != "就绪" {
		t.Fatalf("%+v %v", task, err)
	}
	b, _ := os.ReadFile(filepath.Join(p, "dup"))
	if string(b) != "alpha\nbeta\nbeta\n" {
		t.Fatalf("ambiguous edit changed file: %q", b)
	}
	body := strings.Join(model.requests(), "\n")
	if !strings.Contains(body, "出现 2 次") {
		t.Fatalf("ambiguity not reported back to model: %s", body)
	}
}

func TestTreeLocalSkipsSensitiveAndHeavyDirs(t *testing.T) {
	dir := t.TempDir()
	for _, d := range []string{"docs", "node_modules/pkg", "build", "vendor/x"} {
		if err := os.MkdirAll(filepath.Join(dir, filepath.FromSlash(d)), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "docs", "guide.md"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("SECRET=1"), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	out, err := treeLocal(root, ".", 3)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"docs/", "guide.md"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in %q", want, out)
		}
	}
	for _, bad := range []string{"node_modules", "build/", "vendor", ".env"} {
		if strings.Contains(out, bad) {
			t.Fatalf("leaked %q in %q", bad, out)
		}
	}
}

func TestSensitivePathRejected(t *testing.T) {
	e := engine(t)
	p := fixture(t)
	if err := os.WriteFile(filepath.Join(p, ".env"), []byte("SECRET=keep\n"), 0600); err != nil {
		t.Fatal(err)
	}
	model := newFake(t,
		`{"write":{"path":".env","content":"SECRET=leak\n"}}`,
		`{"reply":"无法修改 .env"}`,
	)
	if err := e.SaveModelSettings(Settings{Endpoint: model.server.URL, Model: "fixture"}, "", false); err != nil {
		t.Fatal(err)
	}
	k, err := e.Create(Request{Project: p, Goal: "改环境变量"})
	if err != nil {
		t.Fatal(err)
	}
	e.wg.Wait()
	task, _ := e.Task(k)
	if task.Status != "就绪" || len(task.Messages) != 2 || strings.Contains(task.Messages[1].Text, "leak") {
		t.Fatalf("%+v", task)
	}
	b, _ := os.ReadFile(filepath.Join(p, ".env"))
	if string(b) != "SECRET=keep\n" {
		t.Fatalf("sensitive file changed: %q", b)
	}
}

func TestSkillVersions(t *testing.T) {
	e := engine(t)
	doc := "---\nname: triage\ndescription: trace failure\n---\n"
	s, err := e.SaveSkill(Skill{Document: doc + "first"})
	if err != nil {
		t.Fatal(err)
	}
	if err = e.BindSkill("repo", s.Name, s.Version, true); err != nil {
		t.Fatal(err)
	}
	next, err := e.SaveSkill(Skill{Document: doc + "second"})
	if err != nil {
		t.Fatal(err)
	}
	if err = e.BindSkill("repo", s.Name, next.Version, true); err != nil {
		t.Fatal(err)
	}
	old, err := e.skillFor("repo", s.Name, s.Version)
	if err != nil || old.Document != s.Document {
		t.Fatal("old version lost", err)
	}
	if err = e.BindSkill("repo", s.Name, next.Version, false); err != nil {
		t.Fatal(err)
	}
	if _, err = e.skillFor("repo", s.Name, s.Version); err == nil {
		t.Fatal("disabled skill available")
	}
}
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
		task := Task{Request: Request{Project: "repo"}, ID: id(), Tools: gs}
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
	task := Task{Request: Request{Project: "repo"}, ID: id(), Tools: grants}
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

func TestPinnedSkillsAcrossRunningTasks(t *testing.T) {
	e := engine(t)
	p := fixture(t)
	project, err := Inspect(p)
	if err != nil {
		t.Fatal(err)
	}
	p = project.Path
	doc := "---\nname: repair\ndescription: repair fixture\n---\n"
	first, err := e.SaveSkill(Skill{Document: doc + "version-one"})
	if err != nil {
		t.Fatal(err)
	}
	if err = e.BindSkill(p, first.Name, first.Version, true); err != nil {
		t.Fatal(err)
	}
	sent := make(chan string, 2)
	next := make(chan struct{}, 2)
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		sent <- string(b)
		select {
		case <-next:
		case <-r.Context().Done():
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": `{"reply":"done"}`}}}})
	}))
	defer model.Close()
	if err = e.SaveModelSettings(Settings{Endpoint: model.URL, Model: "test"}, "", false); err != nil {
		t.Fatal(err)
	}
	req := Request{Project: p, Goal: "fix", Skill: "repair"}
	a, err := e.Create(req)
	if err != nil {
		t.Fatal(err)
	}
	wait := func() string {
		t.Helper()
		select {
		case msg := <-sent:
			return msg
		case <-time.After(5 * time.Second):
			t.Fatal("model not called")
			return ""
		}
	}
	if !strings.Contains(wait(), "version-one") {
		t.Fatal("missing first version")
	}
	second, err := e.SaveSkill(Skill{Document: doc + "version-two"})
	if err != nil {
		t.Fatal(err)
	}
	if err = e.BindSkill(p, second.Name, second.Version, true); err != nil {
		t.Fatal(err)
	}
	b, err := e.Create(req)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(wait(), "version-two") {
		t.Fatal("missing updated version")
	}
	next <- struct{}{}
	next <- struct{}{}
	e.wg.Wait()
	old, _ := e.Task(a)
	newest, _ := e.Task(b)
	if old.SkillVersion != first.Version || newest.SkillVersion != second.Version || old.Status != "就绪" || newest.Status != "就绪" {
		t.Fatal("pinned task state", old.Problem, newest.Problem)
	}
}

func TestResumeConversationAfterRestart(t *testing.T) {
	p, err := Inspect(fixture(t))
	if err != nil {
		t.Fatal(err)
	}
	data := t.TempDir()
	task := func() Task {
		e, err := Open(data, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer e.Close()
		task := Task{ID: id(), Request: Request{Project: p.Path, Goal: "recover fixture"}, Base: p.Head, Status: "运行中",
			Messages: []Message{{Role: "user", Text: "recover fixture", At: now()}}}
		if err := e.SaveModelSettings(Settings{Endpoint: "http://localhost:1", Model: "unavailable"}, "", false); err != nil {
			t.Fatal(err)
		}
		if err := e.save(&task, "处理中"); err != nil {
			t.Fatal(err)
		}
		return task
	}()
	e, err := Open(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	before, err := e.Task(task.ID)
	if err != nil || before.Status != "待恢复" || len(before.Messages) != 1 {
		t.Fatalf("checkpoint: %+v %v", before, err)
	}
	model := newFake(t,
		`{"write":{"path":"answer","content":"recovered\n"}}`,
		`{"reply":"恢复完成"}`,
	)
	if err = e.SaveModelSettings(Settings{Endpoint: model.server.URL, Model: "fixture"}, "", false); err != nil {
		t.Fatal(err)
	}
	if err := e.Resume(task.ID); err != nil {
		t.Fatal(err)
	}
	e.wg.Wait()
	after, err := e.Task(task.ID)
	if err != nil || after.Status != "就绪" || len(after.Messages) != 2 || after.Messages[1].Text != "恢复完成" {
		t.Fatalf("recovery: %+v %v", after, err)
	}
	b, err := os.ReadFile(filepath.Join(p.Path, "answer"))
	if err != nil || string(b) != "recovered\n" {
		t.Fatal("file not recovered", err)
	}
}

func TestAgentSearchesRepository(t *testing.T) {
	e := engine(t)
	p := fixture(t)
	model := newFake(t,
		`{"search":"local"}`,
		`{"reply":"找到了 answer"}`,
	)
	if err := e.SaveModelSettings(Settings{Endpoint: model.server.URL, Model: "test"}, "", false); err != nil {
		t.Fatal(err)
	}
	k, err := e.Create(Request{Project: p, Goal: "哪里写错了"})
	if err != nil {
		t.Fatal(err)
	}
	e.wg.Wait()
	task, err := e.Task(k)
	if err != nil || task.Status != "就绪" {
		t.Fatalf("%+v %v", task, err)
	}
	body := strings.Join(model.requests(), "\n")
	if !strings.Contains(body, "answer:1:local draft") {
		t.Fatalf("search result missing: %s", body)
	}
}

func TestAgentReadsRepositoryFile(t *testing.T) {
	e := engine(t)
	p := fixture(t)
	model := newFake(t,
		`{"read":"answer"}`,
		`{"write":{"path":"answer","content":"correct\n"}}`,
		`{"reply":"自动上下文"}`,
	)
	if err := e.SaveModelSettings(Settings{Endpoint: model.server.URL, Model: "test"}, "", false); err != nil {
		t.Fatal(err)
	}
	k, err := e.Create(Request{Project: p, Goal: "fix answer"})
	if err != nil {
		t.Fatal(err)
	}
	e.wg.Wait()
	task, err := e.Task(k)
	if err != nil || task.Status != "就绪" {
		t.Fatalf("%+v %v", task, err)
	}
	body := strings.Join(model.requests(), "\n")
	for _, want := range []string{"answer", "local draft"} {
		if !strings.Contains(body, want) {
			t.Fatalf("repository context missing %q", want)
		}
	}
}

func TestAgentSkillsAreProjectScoped(t *testing.T) {
	e := engine(t)
	a, _ := Inspect(fixture(t))
	b, _ := Inspect(fixture(t))
	docA := "---\nname: skill-a\ndescription: project a only\n---\nAAA"
	docB := "---\nname: skill-b\ndescription: project b only\n---\nBBB"
	sa, err := e.SaveSkill(Skill{Document: docA})
	if err != nil {
		t.Fatal(err)
	}
	sb, err := e.SaveSkill(Skill{Document: docB})
	if err != nil {
		t.Fatal(err)
	}
	if err = e.BindSkill(a.Path, sa.Name, sa.Version, true); err != nil {
		t.Fatal(err)
	}
	if err = e.BindSkill(b.Path, sb.Name, sb.Version, true); err != nil {
		t.Fatal(err)
	}
	model := newFake(t, `{"reply":"scoped"}`)
	if err = e.SaveModelSettings(Settings{Endpoint: model.server.URL, Model: "test"}, "", false); err != nil {
		t.Fatal(err)
	}
	k, err := e.Create(Request{Project: a.Path, Goal: "fix"})
	if err != nil {
		t.Fatal(err)
	}
	e.wg.Wait()
	task, err := e.Task(k)
	if err != nil || task.Status != "就绪" || len(task.Skills) != 1 || task.Skills[0].Name != sa.Name {
		t.Fatalf("task snapshots wrong project skills: %+v %v", task, err)
	}
	catalog, _, err := e.agentCatalog(&task)
	if err != nil || len(catalog) != 1 || catalog[0]["name"] != sa.Name {
		t.Fatalf("catalog leaked other projects: %v %v", catalog, err)
	}
}

func TestModelCallsProjectTool(t *testing.T) {
	e := engine(t)
	project, err := Inspect(fixture(t))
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

func TestNativeToolCallsAndPlainReply(t *testing.T) {
	e := engine(t)
	p := fixture(t)
	var mu sync.Mutex
	requests := []string{}
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		requests = append(requests, string(body))
		n := len(requests)
		mu.Unlock()

		if n == 1 {
			json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{
				"role":    "assistant",
				"content": "",
				"tool_calls": []any{map[string]any{
					"id":   "call_read_1",
					"type": "function",
					"function": map[string]string{
						"name":      "read",
						"arguments": `{"path":"answer"}`,
					},
				}},
			}}}})
			return
		}
		// 第二轮不再调用工具，直接返回普通 Markdown 文本。这必须被当成最终回复，
		// 而不是“模型没有返回 JSON”错误。
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{
			"role": "assistant", "content": "答案在 `answer` 文件里。",
		}}}})
	}))
	defer model.Close()
	if err := e.SaveModelSettings(Settings{Endpoint: model.URL, Model: "test"}, "", false); err != nil {
		t.Fatal(err)
	}
	k, err := e.Create(Request{Project: p, Goal: "what is in answer?"})
	if err != nil {
		t.Fatal(err)
	}
	e.wg.Wait()
	task, err := e.Task(k)
	if err != nil || task.Status != "就绪" {
		t.Fatalf("%+v %v", task, err)
	}
	assistant := task.Messages[len(task.Messages)-1]
	if assistant.Text != "答案在 `answer` 文件里。" {
		t.Fatalf("plain reply not accepted: %q", assistant.Text)
	}
	if len(assistant.Steps) != 1 || assistant.Steps[0].Kind != "read" || !strings.Contains(assistant.Steps[0].Output, "local draft") {
		t.Fatalf("native tool step not recorded: %+v", assistant.Steps)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(requests) != 2 {
		t.Fatalf("expected two model requests, got %d", len(requests))
	}
	if !strings.Contains(requests[0], `"tools"`) {
		t.Fatal("first request did not expose tools")
	}
	if !strings.Contains(requests[1], `"tool_call_id":"call_read_1"`) || !strings.Contains(requests[1], "local draft") {
		t.Fatalf("tool result not sent back: %s", requests[1])
	}
}

func TestFallsBackWhenToolsUnsupported(t *testing.T) {
	e := engine(t)
	p := fixture(t)
	var mu sync.Mutex
	requests := []string{}
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		requests = append(requests, string(body))
		mu.Unlock()
		if bytes.Contains(body, []byte(`"tools"`)) {
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, `{"error":{"message":"tools are not supported"}}`)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{
			"role": "assistant", "content": `{"reply":"fallback ok"}`,
		}}}})
	}))
	defer model.Close()
	if err := e.SaveModelSettings(Settings{Endpoint: model.URL, Model: "test"}, "", false); err != nil {
		t.Fatal(err)
	}
	k, err := e.Create(Request{Project: p, Goal: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	e.wg.Wait()
	task, err := e.Task(k)
	if err != nil || task.Status != "就绪" {
		t.Fatalf("%+v %v", task, err)
	}
	assistant := task.Messages[len(task.Messages)-1]
	if assistant.Text != "fallback ok" {
		t.Fatalf("fallback reply: %q", assistant.Text)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(requests) != 2 || !strings.Contains(requests[0], `"tools"`) || strings.Contains(requests[1], `"tools"`) {
		t.Fatalf("fallback requests not as expected: %d", len(requests))
	}
}

func TestDSMLResponseFallsBackToJSONProtocol(t *testing.T) {
	e := engine(t)
	p := fixture(t)
	var mu sync.Mutex
	requests := []string{}
	dsml := "<｜｜DSML｜｜ calls>\n<｜｜DSML｜｜ invoke name=\"read\":\"README.md\"}</｜｜DSML｜｜ parameter>\n</｜｜DSML｜｜ invoke>\n</｜｜DSML｜｜ calls>"
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		requests = append(requests, string(body))
		mu.Unlock()
		content := `{"reply":"dsml fallback ok"}`
		if bytes.Contains(body, []byte(`"tools"`)) {
			content = dsml
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{
			"role": "assistant", "content": content,
		}}}})
	}))
	defer model.Close()
	if err := e.SaveModelSettings(Settings{Endpoint: model.URL, Model: "test"}, "", false); err != nil {
		t.Fatal(err)
	}
	k, err := e.Create(Request{Project: p, Goal: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	e.wg.Wait()
	task, err := e.Task(k)
	if err != nil || task.Status != "就绪" {
		t.Fatalf("%+v %v", task, err)
	}
	assistant := task.Messages[len(task.Messages)-1]
	if assistant.Text != "dsml fallback ok" {
		t.Fatalf("dsml fallback reply: %q", assistant.Text)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(requests) != 2 || !strings.Contains(requests[0], `"tools"`) || strings.Contains(requests[1], `"tools"`) {
		t.Fatalf("dsml fallback requests not as expected: %d", len(requests))
	}
}

func TestSameProjectConversationsRunConcurrently(t *testing.T) {
	e := engine(t)
	a := fixture(t)
	b := a
	release := make(chan struct{})
	var mu sync.Mutex
	started := 0
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		started++
		mu.Unlock()
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": `{"reply":"done"}`}}}})
	}))
	defer model.Close()
	if err := e.SaveModelSettings(Settings{Endpoint: model.URL, Model: "test"}, "", false); err != nil {
		t.Fatal(err)
	}
	ka, err := e.Create(Request{Project: a, Goal: "项目 A"})
	if err != nil {
		t.Fatal(err)
	}
	kb, err := e.Create(Request{Project: b, Goal: "项目 B"})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		mu.Lock()
		n := started
		mu.Unlock()
		if n >= 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("conversations are serialized, started=%d", n)
		}
		time.Sleep(20 * time.Millisecond)
	}
	close(release)
	e.wg.Wait()
	ta, err := e.Task(ka)
	if err != nil || ta.Status != "就绪" {
		t.Fatalf("project a: %+v %v", ta, err)
	}
	tb, err := e.Task(kb)
	if err != nil || tb.Status != "就绪" {
		t.Fatalf("project b: %+v %v", tb, err)
	}
	if ta.Project != tb.Project || ta.ID == tb.ID {
		t.Fatal("expected independent conversations in the same project")
	}
}
