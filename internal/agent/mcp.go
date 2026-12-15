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
	"sync/atomic"
	"time"
)

type Server struct {
	ID, Name, Transport, Command, Dir, URL, Version string
	Args                                            []string
	Env, Secrets                                    map[string]string
	// Token 兼容旧 Bearer 配置。HTTP 请求头和敏感环境变量值只存入 config/tokens.json。
	Token   string
	Headers map[string]string `json:",omitempty"`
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
	version string
	headers map[string]string
	// tools 是最近一次发现的工具清单。刷新和读取都通过原子指针完成，
	// 这样 tools/list 的网络往返不会挡住读取清单的界面。
	tools atomic.Pointer[[]Tool]
	at    string
}

func (c *connection) close() { c.session.Close() }

// toolList 返回工具清单的副本，调用方可以随意持有和修改。
func (c *connection) toolList() []Tool {
	if p := c.tools.Load(); p != nil {
		return append([]Tool(nil), (*p)...)
	}
	return nil
}

type authTransport struct {
	token   string
	headers map[string]string
}

func (a authTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	if a.token != "" {
		r.Header.Set("Authorization", "Bearer "+a.token)
	}
	for name, value := range a.headers {
		r.Header.Set(name, value)
	}
	return http.DefaultTransport.RoundTrip(r)
}
func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
func (e *Engine) SaveServer(s Server) (Server, error) {
	if strings.TrimSpace(s.Name) == "" {
		return s, errors.New("请输入名称")
	}
	switch s.Transport {
	case "stdio":
		s.Headers = nil
		if !filepath.IsAbs(s.Command) {
			return s, errors.New("程序需要绝对路径")
		}
	case "http":
		if err := validateHeaders(s.Headers, s.Token); err != nil {
			return s, err
		}
		for name := range s.Headers {
			switch http.CanonicalHeaderKey(name) {
			case "Accept", "Content-Type", "Mcp-Session-Id", "Mcp-Protocol-Version", "Last-Event-Id":
				return s, errors.New("该请求头由 MCP 协议管理")
			}
		}
		if err := validateEndpoint(s.URL); err != nil {
			return s, err
		}
	default:
		return s, errors.New("传输类型无效")
	}
	if err := validSecret(s.Token); err != nil {
		return s, err
	}
	for name, v := range s.Secrets {
		if strings.TrimSpace(name) == "" {
			return s, errors.New("敏感环境变量名不能为空")
		}
		if err := validSecret(v); err != nil {
			return s, err
		}
	}
	if s.ID == "" {
		s.ID = id()
	}
	token, secrets, headers := s.Token, s.Secrets, s.Headers
	s.Headers = nil
	// 凭据不进 SQLite，也不参与版本摘要：轮换 Token 不会让已授权的工具失效。
	names := map[string]string{}
	values := map[string]string{serverTokenKey(s.ID): token, serverTokenKey(s.ID) + ":headers": encodeHeaders(headers)}
	for name, v := range secrets {
		names[name] = ""
		values[serverSecretKey(s.ID, name)] = v
	}
	if len(names) == 0 {
		names = nil
	}
	s.Token, s.Secrets = "", names
	s.Version = ""
	b, _ := json.Marshal(s)
	s.Version = digest(b)
	if err := put(e.db, "server", s.ID, s); err != nil {
		return s, err
	}
	if err := e.replaceTokens("server:"+s.ID+":", values); err != nil {
		return s, err
	}
	s.Token, s.Secrets, s.Headers = token, secrets, headers
	// 配置已变，旧会话立即失效：锁内只摘下指针，关闭放到锁外。
	e.mu.Lock()
	old := e.detach(s.ID)
	e.mu.Unlock()
	closeSession(old)
	return s, nil
}

// fillServerTokens 把凭据文件里的值回填到从 SQLite 读出的服务配置。
func fillServerTokens(s *Server, tokens map[string]string) error {
	s.Token = tokens[serverTokenKey(s.ID)]
	for name := range s.Secrets {
		s.Secrets[name] = tokens[serverSecretKey(s.ID, name)]
	}
	h, err := decodeHeaders(tokens[serverTokenKey(s.ID)+":headers"], s.Token)
	s.Headers = h
	return err
}

// server 读取一个服务配置并回填凭据，连接和调用都从这里取 Token。
func (e *Engine) server(k string) (Server, error) {
	s, err := get[Server](e, "server", k)
	if err != nil {
		return s, err
	}
	tokens, err := e.readTokens()
	if err != nil {
		return s, err
	}
	err = fillServerTokens(&s, tokens)
	return s, err
}

// detach 在已持有 e.mu 时摘下会话。关闭会话要等子进程退出或连接收尾，
// 调用方必须把关闭放到锁外，避免占住全局锁。
func (e *Engine) detach(k string) *connection {
	c := e.sessions[k]
	delete(e.sessions, k)
	return c
}

// session 在锁内取出会话指针，之后的调用都不再持有 e.mu。
func (e *Engine) session(k string) *connection {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.sessions[k]
}

func closeSession(c *connection) {
	if c != nil {
		c.close()
	}
}

func (e *Engine) Disconnect(k string) {
	e.mu.Lock()
	old := e.detach(k)
	e.mu.Unlock()
	closeSession(old)
}
func (e *Engine) RemoveServer(k string) error {
	e.mu.Lock()
	old := e.detach(k)
	e.mu.Unlock()
	closeSession(old)
	if _, err := e.db.Exec(`DELETE FROM objects WHERE (kind='server' AND id=?) OR (kind='grant' AND json_extract(data,'$.Server')=?) OR (kind='last-connection' AND id=?)`, k, k, k); err != nil {
		return err
	}
	return e.replaceTokens("server:"+k+":", nil)
}
func (e *Engine) Servers() ([]ServerView, error) {
	ss, err := list[Server](e, "server")
	if err != nil {
		return nil, err
	}
	tokens, err := e.readTokens()
	if err != nil {
		return nil, err
	}
	e.mu.Lock()
	live := make(map[string]*connection, len(e.sessions))
	for k, c := range e.sessions {
		live[k] = c
	}
	e.mu.Unlock()
	out := []ServerView{}
	for _, s := range ss {
		if err := fillServerTokens(&s, tokens); err != nil {
			return nil, err
		}
		v := ServerView{Server: s}
		v.LastSuccess, _ = get[string](e, "last-connection", s.ID)
		if c := live[s.ID]; c != nil {
			v.Connected = true
			v.Tools = c.toolList()
			v.LastSuccess = c.at
		}
		out = append(out, v)
	}
	return out, nil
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
	s, err := e.server(k)
	if err != nil {
		return err
	}
	// 先摘下并关闭旧会话，再在锁外完成握手与工具发现。
	e.mu.Lock()
	old := e.detach(k)
	e.mu.Unlock()
	closeSession(old)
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
		for name, v := range s.Secrets {
			if v == "" {
				return fmt.Errorf("环境变量 %s 未填写 Token", name)
			}
			cmd.Env = append(cmd.Env, name+"="+v)
		}
		tr = &mcp.CommandTransport{Command: cmd, TerminateDuration: time.Second}
	} else {
		tr = &mcp.StreamableClientTransport{Endpoint: s.URL, HTTPClient: &http.Client{Transport: authTransport{s.Token, s.Headers}, CheckRedirect: noRedirect}, MaxRetries: -1}
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "devops-agent", Version: "0.1"}, nil).Connect(ctx, tr, nil)
	if err != nil {
		return fmt.Errorf("连接失败: %s", redact(maskHeaders(err.Error(), s.Headers)))
	}
	tools, err := discover(ctx, session)
	if err != nil {
		session.Close()
		return errors.New(redact(maskHeaders(err.Error(), s.Headers)))
	}
	at := now()
	if err := put(e.db, "last-connection", k, at); err != nil {
		session.Close()
		return err
	}
	// 握手期间配置可能被改过，版本对不上就丢弃这次连接。
	if latest, err := get[Server](e, "server", k); err != nil || latest.Version != s.Version {
		session.Close()
		return errors.New("服务器配置已变更，请重新连接")
	}
	c := &connection{session: session, version: s.Version, at: at, headers: s.Headers}
	c.tools.Store(&tools)
	// 并发连接同一服务时后来者覆盖先来者，被覆盖的会话同样在锁外关闭。
	e.mu.Lock()
	prev := e.sessions[k]
	e.sessions[k] = c
	e.mu.Unlock()
	closeSession(prev)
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
	id := grantKey(project, k, name)
	if !allowed {
		return e.remove("grant", id)
	}
	s, err := get[Server](e, "server", k)
	if err != nil {
		return err
	}
	if c := e.session(k); c != nil && c.version == s.Version {
		for _, t := range c.toolList() {
			if t.Name == name {
				return put(e.db, "grant", id, Grant{project, k, s.Version, name, t.Hash})
			}
		}
	}
	return errors.New("请先连接并刷新工具清单")
}
func (e *Engine) Call(ctx context.Context, g Grant, args map[string]any) (string, error) {
	current, err := get[Grant](e, "grant", grantKey(g.Project, g.Server, g.Tool))
	if err != nil || current != g {
		return "", errors.New("工具授权已失效")
	}
	s, err := get[Server](e, "server", g.Server)
	if err != nil || s.Version != g.Version {
		return "", errors.New("服务器配置已变更")
	}
	c := e.session(g.Server)
	if c == nil || c.version != g.Version {
		return "", errors.New("请先连接服务器")
	}
	// 刷新工具清单和发起调用都是网络往返，期间不持有 e.mu；会话被断开时调用自行失败。
	tools, err := discover(ctx, c.session)
	if err != nil {
		return "", errors.New(redact(maskHeaders(err.Error(), c.headers)))
	}
	c.tools.Store(&tools)
	for _, t := range tools {
		if t.Name == g.Tool && t.Hash == g.Hash {
			r, err := c.session.CallTool(ctx, &mcp.CallToolParams{Name: g.Tool, Arguments: args})
			if err != nil {
				return "", errors.New(redact(maskHeaders(err.Error(), c.headers)))
			}
			data, err := json.Marshal(r.Content)
			if len(data) > 65536 {
				return "", errors.New("结果超过 64 KiB")
			}
			if r.IsError {
				return "", errors.New(redact(maskHeaders(string(data), c.headers)))
			}
			return redact(maskHeaders(string(data), c.headers)), err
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
