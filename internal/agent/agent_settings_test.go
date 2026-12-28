package agent

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"devops-agent/internal/coding"
)

func TestAgentSettingsLifecycle(t *testing.T) {
	dir := t.TempDir()
	legacy := filepath.Join(dir, "config/acp.json")
	if err := os.MkdirAll(filepath.Dir(legacy), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacy, []byte(`[{"id":"prior","name":"Prior","command":"/bin/echo","args":["--acp"]}]`), 0600); err != nil {
		t.Fatal(err)
	}
	e, err := Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if e != nil {
			e.Close()
		}
	}()
	cfg := e.AgentSettings().Config
	if len(cfg.Agents) != 4 || cfg.Agents[3].ID != "acp:prior" {
		t.Fatal(cfg)
	}
	if e.SaveAgent(cfg.Revision, AgentDefinition{Name: "invalid", Command: "./tool"}) == nil {
		t.Fatal("relative executable accepted")
	}
	if err = e.SaveAgent(cfg.Revision, AgentDefinition{Name: "Local", Command: "/bin/echo", Args: []string{"one two"}, Model: "m"}); err != nil {
		t.Fatal(err)
	}
	next := e.AgentSettings().Config
	a := next.Agents[4]
	if e.SetDefaultAgent(cfg.Revision, a.ID) == nil {
		t.Fatal("stale settings accepted")
	}
	if err = e.SetDefaultAgent(next.Revision, a.ID); err != nil {
		t.Fatal(err)
	}
	e.Close()
	e, err = Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	next = e.AgentSettings().Config
	if next.Default != a.ID || !slices.Equal(next.Agents[4].Args, a.Args) {
		t.Fatal(next)
	}
	req := Request{}
	e.applyAgentDefaults(&req)
	if req.AgentID != a.ID || req.ModelID != "m" {
		t.Fatal(req)
	}
	override := Request{AgentID: a.ID, ModelID: "override"}
	e.applyAgentDefaults(&override)
	if override.ModelID != "override" {
		t.Fatal(override)
	}
	incident := Request{IncidentID: "incident"}
	e.applyAgentDefaults(&incident)
	if coding.AgentID(incident.AgentID) != coding.Builtin {
		t.Fatal("incident routed to external agent")
	}
	a.Name = "renamed"
	a.Disabled = true
	if err = e.SaveAgent(next.Revision, a); err != nil {
		t.Fatal(err)
	}
	next = e.AgentSettings().Config
	if e.lookupRuntime(a.ID) != nil || next.Default != coding.Builtin || next.Agents[4].Name != "renamed" {
		t.Fatal(next)
	}
	if e.SetDefaultAgent(next.Revision, a.ID) == nil || e.DeleteAgent(next.Revision, "codex") == nil {
		t.Fatal("invalid action accepted")
	}
	if err = e.DeleteAgent(next.Revision, a.ID); err != nil {
		t.Fatal(err)
	}
	stat, err := os.Stat(e.agentPath())
	if err != nil || stat.Mode().Perm() != 0600 {
		t.Fatal(stat, err)
	}
	if len(e.AgentSettings().Config.Agents) != 4 {
		t.Fatal("wrong list after delete")
	}
}

func TestDisabledAgentKeepsHistory(t *testing.T) {
	e := engine(t)
	task := Task{ID: "existing", Request: Request{AgentID: "codex", Project: "p"}, Messages: []Message{{Role: "assistant", Text: "old"}}}
	if err := e.save(&task, ""); err != nil {
		t.Fatal(err)
	}
	cfg := e.AgentSettings().Config
	a := cfg.Agents[0]
	a.Disabled = true
	if err := e.SaveAgent(cfg.Revision, a); err != nil {
		t.Fatal(err)
	}
	if e.Send(task.ID, "new") == nil {
		t.Fatal("disabled agent accepted message")
	}
	view, err := e.TaskView("p", task.ID)
	if err != nil || len(view.Messages) != 1 || view.AgentID != "codex" {
		t.Fatal(view, err)
	}
}
func TestAgentConfigurationFailure(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "config"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config/agents.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	e, err := Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if e.AgentSettings().Problem == "" || e.SetDefaultAgent("", "claude") == nil {
		t.Fatal("corrupt config overwritten")
	}
}

func TestInstalledAgentDiagnostics(t *testing.T) {
	if os.Getenv("DEVOPS_DIAGNOSTICS") != "1" {
		t.Skip("requires configured local agents")
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	e := &Engine{Dir: filepath.Join(dir, "DevOps Agent")}
	e.loadAgents()
	settings := e.AgentSettings()
	if settings.Problem != "" {
		t.Fatal(settings.Problem)
	}
	for _, a := range settings.Config.Agents[:3] {
		t.Run(a.ID, func(t *testing.T) {
			info, err := e.TestAgent(context.Background(), a)
			if err != nil || info.Path == "" || info.Path != settings.Paths[a.ID] || len(info.Models) == 0 {
				t.Fatalf("path or model detection failed %v", err)
			}
			t.Log(info.Version, len(info.Models))
		})
	}
}
