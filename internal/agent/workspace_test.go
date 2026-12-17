package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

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
