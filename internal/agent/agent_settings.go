package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"devops-agent/internal/coding"
	"devops-agent/internal/coding/acp"
	"devops-agent/internal/coding/codex"
	"devops-agent/internal/credential"
	"devops-agent/internal/identity"
)

type AgentDefinition struct {
	ID, Name, Command, Model string
	Args                     []string
	Disabled                 bool
}
type AgentConfig struct {
	Revision, Default string
	Agents            []AgentDefinition
}
type AgentChoice struct {
	ID, Name, Model string
	Disabled        bool
}
type ACPList struct {
	Agents                     []AgentChoice
	Default, Revision, Problem string
}
type AgentSettings struct {
	Config  AgentConfig
	Paths   map[string]string
	Problem string
}
type AgentTest struct {
	Path, Version, Account, Notice string
	Models                         []string
}

func (e *Engine) agentPath() string { return filepath.Join(e.Dir, "config", "agents.json") }

func (e *Engine) loadAgents() {
	cfg := AgentConfig{Default: coding.Builtin, Agents: []AgentDefinition{
		{ID: codex.ID, Name: "Codex"}, {ID: "claude", Name: "Claude Code"}, {ID: "deepseek", Name: "DeepSeek Harness"},
	}}
	data, err := os.ReadFile(e.agentPath())
	if errors.Is(err, os.ErrNotExist) {
		// First save imports the previous private configuration. Leave the original untouched.
		legacy, loadErr := acp.Load(e.Dir)
		err = loadErr
		for _, r := range legacy[2:] {
			cfg.Agents = append(cfg.Agents, AgentDefinition{ID: r.ID, Name: r.Name, Command: r.Command, Args: r.Args})
		}
	} else if err == nil {
		var saved AgentConfig
		if err = json.Unmarshal(data, &saved); err == nil {
			if err = validateConfig(saved); err == nil {
				cfg = saved
			}
		}
	}
	if err != nil {
		e.agentProblem = "Agent 配置读取失败，未覆盖原文件：" + err.Error()
	}
	e.installAgents(cfg)
}

func validateConfig(cfg AgentConfig) error {
	seen := map[string]bool{}
	validDefault := cfg.Default == coding.Builtin
	for _, a := range cfg.Agents {
		if seen[a.ID] {
			return errors.New("重复的 Agent ID")
		}
		seen[a.ID] = true
		if a.ID == cfg.Default && !a.Disabled {
			validDefault = true
		}
		if err := validateDefinition(a); err != nil {
			return err
		}
	}
	if !seen["codex"] || !seen["claude"] || !seen["deepseek"] || !validDefault {
		return errors.New("缺少预设或默认 Agent 不可用")
	}
	return nil
}
func validateDefinition(a AgentDefinition) error {
	custom := strings.HasPrefix(a.ID, "acp:")
	if !custom && a.ID != "codex" && a.ID != "claude" && a.ID != "deepseek" {
		return errors.New("无效的 Agent 类型")
	}
	if strings.TrimSpace(a.Name) == "" || len(a.Name) > 256 {
		return errors.New("请填写 Agent 名称")
	}
	if (custom || a.Command != "") && !filepath.IsAbs(a.Command) {
		return errors.New("请选择可执行文件的绝对路径")
	}
	if !custom && len(a.Args) > 0 {
		return errors.New("预设 Agent 不允许自定义启动参数")
	}
	if len(a.Args) > 128 || len(a.Model) > 512 {
		return errors.New("启动参数或模型名称过长")
	}
	for _, v := range a.Args {
		if len(v) > 8192 || strings.ContainsRune(v, 0) {
			return errors.New("无效的启动参数")
		}
	}
	return nil
}
func (a AgentDefinition) runtime(dir string) coding.Runtime {
	if a.ID == codex.ID {
		return codex.Runtime{Command: a.Command}
	}
	r := acp.Runtime{ID: a.ID, Name: a.Name, Command: a.Command, Args: a.Args}
	if a.ID == "deepseek" {
		r.Args = []string{"--profile", "acp"}
		if r.Command == "" {
			r.Command = "dsh"
		}
	}
	if a.ID == "claude" && r.Command == "" {
		r.Command = "claude-agent-acp"
	}
	return r.WithDir(dir)
}

// Published configs are immutable. Active turns retain the runtime they opened.
func (e *Engine) installAgents(cfg AgentConfig) {
	runtimes := map[string]coding.Runtime{}
	for _, a := range cfg.Agents {
		if !a.Disabled {
			runtimes[a.ID] = a.runtime(e.Dir)
		}
	}
	e.agents = cfg
	e.runtimes = runtimes
}
func (e *Engine) lookupRuntime(id string) coding.Runtime {
	e.agentMu.RLock()
	defer e.agentMu.RUnlock()
	return e.runtimes[id]
}
func (e *Engine) applyAgentDefaults(r *Request) {
	e.agentMu.RLock()
	defer e.agentMu.RUnlock()
	if r.AgentID == "" && r.ModelID == "" && r.Skill == "" && r.IncidentID == "" {
		r.AgentID = e.agents.Default
	}
	for _, a := range e.agents.Agents {
		if a.ID == r.AgentID && r.ModelID == "" {
			r.ModelID = a.Model
		}
	}
}
func (e *Engine) ACPAgents() ACPList {
	e.agentMu.RLock()
	defer e.agentMu.RUnlock()
	out := ACPList{Default: e.agents.Default, Revision: e.agents.Revision, Problem: e.agentProblem}
	for _, a := range e.agents.Agents {
		out.Agents = append(out.Agents, AgentChoice{a.ID, a.Name, a.Model, a.Disabled})
	}
	return out
}
func (e *Engine) AgentSettings() AgentSettings {
	e.agentMu.RLock()
	cfg, problem := e.agents, e.agentProblem
	e.agentMu.RUnlock()
	paths := map[string]string{}
	for _, a := range cfg.Agents {
		switch r := a.runtime(e.Dir).(type) {
		case codex.Runtime:
			paths[a.ID], _ = r.Path()
		case acp.Runtime:
			paths[a.ID], _ = r.Path()
		}
	}
	return AgentSettings{cfg, paths, problem}
}

func (e *Engine) changeAgents(revision string, change func(*AgentConfig) error) error {
	e.agentMu.Lock()
	defer e.agentMu.Unlock()
	if e.agentProblem != "" {
		return errors.New(e.agentProblem)
	}
	cfg := e.agents
	if cfg.Revision != revision {
		return errors.New("Agent 配置已更新，请刷新后重试")
	}
	cfg.Agents = slices.Clone(cfg.Agents)
	if err := change(&cfg); err != nil {
		return err
	}
	if err := validateConfig(cfg); err != nil {
		return err
	}
	cfg.Revision = identity.NewID()
	if err := credential.WritePrivateJSON(e.agentPath(), cfg); err != nil {
		return err
	}
	e.installAgents(cfg)
	return nil
}
func (e *Engine) SetDefaultAgent(rev, id string) error {
	return e.changeAgents(rev, func(c *AgentConfig) error { c.Default = id; return nil })
}
func (e *Engine) SaveAgent(rev string, a AgentDefinition) error {
	return e.changeAgents(rev, func(c *AgentConfig) error {
		a.Name = strings.TrimSpace(a.Name)
		a.Command = strings.TrimSpace(a.Command)
		a.Model = strings.TrimSpace(a.Model)
		a.Args = slices.Clone(a.Args)
		if a.ID == "" {
			a.ID = "acp:" + identity.NewID()
			c.Agents = append(c.Agents, a)
			return nil
		}
		for i, old := range c.Agents {
			if old.ID != a.ID {
				continue
			}
			if !strings.HasPrefix(a.ID, "acp:") {
				a.Name = old.Name
			}
			c.Agents[i] = a
			if a.Disabled && a.ID == c.Default {
				c.Default = coding.Builtin
			}
			return nil
		}
		return errors.New("Agent 不存在")
	})
}
func (e *Engine) DeleteAgent(rev, id string) error {
	return e.changeAgents(rev, func(c *AgentConfig) error {
		for i, a := range c.Agents {
			if a.ID == id && strings.HasPrefix(id, "acp:") {
				c.Agents = slices.Delete(c.Agents, i, i+1)
				if c.Default == id {
					c.Default = coding.Builtin
				}
				return nil
			}
		}
		return errors.New("仅可删除自定义 Agent")
	})
}
func (e *Engine) ACPInfo(ctx context.Context, id string) acp.Info {
	r, ok := e.lookupRuntime(id).(acp.Runtime)
	if !ok {
		return acp.Info{Problem: "Agent 已停用或未注册", Unavailable: true}
	}
	return r.Detect(ctx)
}
func (e *Engine) CodexInfo(ctx context.Context) codex.Info {
	r, ok := e.lookupRuntime(codex.ID).(codex.Runtime)
	if !ok {
		return codex.Info{Problem: "Codex 已停用"}
	}
	return r.Detect(ctx)
}
func (e *Engine) TestAgent(ctx context.Context, a AgentDefinition) (AgentTest, error) {
	if a.ID == "" {
		a.ID = "acp:draft"
	}
	if err := validateDefinition(a); err != nil {
		return AgentTest{}, err
	}
	switch r := a.runtime(e.Dir).(type) {
	case codex.Runtime:
		v := r.Detect(ctx)
		if v.Problem != "" {
			return AgentTest{}, errors.New(v.Problem)
		}
		return AgentTest{Version: v.Version, Path: v.Path, Models: v.Models, Account: v.Account}, nil
	case acp.Runtime:
		info, models, err := r.Probe(ctx)
		if err != nil {
			return AgentTest{}, fmt.Errorf("连接失败：%w", err)
		}
		return AgentTest{Version: info.Version, Path: info.Path, Notice: info.Problem, Models: models}, nil
	}
	return AgentTest{}, errors.New("未知 Agent")
}
