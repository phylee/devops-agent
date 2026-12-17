package agent

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"devops-agent/internal/workspace"
)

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

func TestPinnedSkillsAcrossRunningTasks(t *testing.T) {
	e := engine(t)
	p := fixture(t)
	project, err := workspace.Inspect(p)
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

func TestAgentSkillsAreProjectScoped(t *testing.T) {
	e := engine(t)
	a, _ := workspace.Inspect(fixture(t))
	b, _ := workspace.Inspect(fixture(t))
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
