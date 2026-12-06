package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type Server struct {
	ID, Name, Transport, Command, Dir, URL, KeyRef, Version string
	Args                                                    []string
	Env, SecretEnv                                          map[string]string
}
type Tool struct {
	Name, Description, Hash string
	Schema                  json.RawMessage
}
type ServerView struct {
	Server
	Connected   bool
	LastSuccess string
	Tools       []Tool
}
type Grant struct{ Project, Server, Version, Tool, Hash string }
type connection struct {
	session *mcp.ClientSession
	tools   []Tool
	at      string
}

func (c *connection) close() { c.session.Close() }

type authTransport struct{ token string }

func (a authTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	if a.token != "" {
		r.Header.Set("Authorization", "Bearer "+a.token)
	}
	return http.DefaultTransport.RoundTrip(r)
}
func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
func (e *Engine) SaveServer(s Server) (Server, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if strings.TrimSpace(s.Name) == "" {
		return s, errors.New("请输入名称")
	}
	switch s.Transport {
	case "stdio":
		if !filepath.IsAbs(s.Command) {
			return s, errors.New("程序需要绝对路径")
		}
	case "http":
		if err := validateEndpoint(s.URL); err != nil {
			return s, err
		}
	default:
		return s, errors.New("传输类型无效")
	}
	if s.ID == "" {
		s.ID = id()
	}
	s.Version = ""
	b, _ := json.Marshal(s)
	s.Version = digest(b)
	if err := put(e.db, "server", s.ID, s); err != nil {
		return s, err
	}
	e.disconnect(s.ID)
	return s, nil
}
func (e *Engine) disconnect(k string) {
	if c := e.sessions[k]; c != nil {
		c.close()
		delete(e.sessions, k)
	}
}
func (e *Engine) Disconnect(k string) { e.mu.Lock(); defer e.mu.Unlock(); e.disconnect(k) }
func (e *Engine) RemoveServer(k string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.disconnect(k)
	_, err := e.db.Exec(`DELETE FROM objects WHERE (kind='server' AND id=?) OR (kind='grant' AND json_extract(data,'$.Server')=?) OR (kind='last-connection' AND id=?)`, k, k, k)
	return err
}
func (e *Engine) Servers() ([]ServerView, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	ss, err := list[Server](e, "server")
	out := []ServerView{}
	for _, s := range ss {
		v := ServerView{Server: s}
		v.LastSuccess, _ = get[string](e, "last-connection", s.ID)
		if c := e.sessions[s.ID]; c != nil {
			v.Connected = true
			v.Tools = c.tools
			v.LastSuccess = c.at
		}
		out = append(out, v)
	}
	return out, err
}
func discover(ctx context.Context, s *mcp.ClientSession) ([]Tool, error) {
	out := []Tool{}
	if s.InitializeResult().Capabilities.Tools == nil {
		return out, nil
	}
	for t, err := range s.Tools(ctx, nil) {
		if err != nil {
			return nil, err
		}
		schema, err := json.Marshal(t.InputSchema)
		if err != nil {
			return nil, err
		}
		out = append(out, Tool{t.Name, t.Description, digest(schema), schema})
		if len(out) > 1000 {
			return nil, errors.New("工具数量超出限制")
		}
	}
	return out, nil
}
func (e *Engine) Connect(k string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	s, err := get[Server](e, "server", k)
	if err != nil {
		return err
	}
	e.disconnect(k)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var tr mcp.Transport
	if s.Transport == "stdio" {
		cmd := exec.Command(s.Command, s.Args...)
		cmd.Dir = s.Dir
		cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
		for k, v := range s.Env {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
		for k, ref := range s.SecretEnv {
			v, err := key(ctx, ref)
			if err != nil {
				return err
			}
			cmd.Env = append(cmd.Env, k+"="+v)
		}
		tr = &mcp.CommandTransport{Command: cmd, TerminateDuration: time.Second}
	} else {
		v, err := key(ctx, s.KeyRef)
		if err != nil {
			return err
		}
		tr = &mcp.StreamableClientTransport{Endpoint: s.URL, HTTPClient: &http.Client{Transport: authTransport{v}, CheckRedirect: noRedirect}, MaxRetries: -1}
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "devops-agent", Version: "0.1"}, nil).Connect(ctx, tr, nil)
	if err != nil {
		return fmt.Errorf("连接失败: %s", redact(err.Error()))
	}
	tools, err := discover(ctx, session)
	if err != nil {
		session.Close()
		return err
	}
	at := now()
	if err := put(e.db, "last-connection", k, at); err != nil {
		session.Close()
		return err
	}
	e.sessions[k] = &connection{session, tools, at}
	return nil
}
func grantKey(p, s, t string) string { b, _ := json.Marshal([]string{p, s, t}); return digest(b) }
func (e *Engine) Grants(project string) ([]Grant, error) {
	all, err := list[Grant](e, "grant")
	out := []Grant{}
	for _, g := range all {
		if g.Project == project {
			out = append(out, g)
		}
	}
	return out, err
}
func (e *Engine) Allow(project, k, name string, allowed bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	id := grantKey(project, k, name)
	if !allowed {
		return e.remove("grant", id)
	}
	s, err := get[Server](e, "server", k)
	if err != nil {
		return err
	}
	if c := e.sessions[k]; c != nil {
		for _, t := range c.tools {
			if t.Name == name {
				return put(e.db, "grant", id, Grant{project, k, s.Version, name, t.Hash})
			}
		}
	}
	return errors.New("请先连接并刷新工具清单")
}
func (e *Engine) Call(ctx context.Context, g Grant, args map[string]any) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	current, err := get[Grant](e, "grant", grantKey(g.Project, g.Server, g.Tool))
	if err != nil || current != g {
		return "", errors.New("工具授权已失效")
	}
	s, err := get[Server](e, "server", g.Server)
	if err != nil || s.Version != g.Version {
		return "", errors.New("服务器配置已变更")
	}
	c := e.sessions[g.Server]
	if c == nil {
		return "", errors.New("请先连接服务器")
	}
	c.tools, err = discover(ctx, c.session)
	if err != nil {
		return "", err
	}
	for _, t := range c.tools {
		if t.Name == g.Tool && t.Hash == g.Hash {
			r, err := c.session.CallTool(ctx, &mcp.CallToolParams{Name: g.Tool, Arguments: args})
			if err != nil {
				return "", err
			}
			data, err := json.Marshal(r.Content)
			if len(data) > 65536 {
				return "", errors.New("结果超过 64 KiB")
			}
			if r.IsError {
				return "", errors.New(redact(string(data)))
			}
			return redact(string(data)), err
		}
	}
	return "", errors.New("工具定义已改变，请重新授权")
}

func (e *Engine) CallTask(ctx context.Context, task, server, name string, args map[string]any) (string, error) {
	t, err := e.Task(task)
	if err != nil {
		return "", err
	}
	for _, g := range t.Tools {
		if g.Server == server && g.Tool == name {
			if _, err := e.db.Exec("INSERT INTO events(task,at,message) VALUES(?,?,?)", task, now(), "模型请求 MCP 工具 "+server+"/"+name); err != nil {
				return "", err
			}
			out, err := e.Call(ctx, g, args)
			msg := out
			if err != nil {
				msg = redact(err.Error())
			}
			_, saveErr := e.db.Exec("INSERT INTO events(task,at,message) VALUES(?,?,?)", task, now(), name+" · "+msg)
			e.changed(task)
			if err != nil {
				return "", err
			}
			return out, saveErr
		}
	}
	return "", errors.New("该工具未包含在此任务授权中")
}
