package agent

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"devops-agent/internal/credential"
	"devops-agent/internal/httpclient"
	"devops-agent/internal/identity"
	mcpclient "devops-agent/internal/mcp"
)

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
		if err := httpclient.ValidateHeaders(s.Headers, s.Token); err != nil {
			return s, err
		}
		for name := range s.Headers {
			switch http.CanonicalHeaderKey(name) {
			case "Accept", "Content-Type", "Mcp-Session-Id", "Mcp-Protocol-Version", "Last-Event-Id":
				return s, errors.New("该请求头由 MCP 协议管理")
			}
		}
		if err := httpclient.ValidateEndpoint(s.URL); err != nil {
			return s, err
		}
	default:
		return s, errors.New("传输类型无效")
	}
	if err := credential.ValidSecret(s.Token); err != nil {
		return s, err
	}
	for name, v := range s.Secrets {
		if strings.TrimSpace(name) == "" {
			return s, errors.New("敏感环境变量名不能为空")
		}
		if err := credential.ValidSecret(v); err != nil {
			return s, err
		}
	}
	if s.ID == "" {
		s.ID = identity.NewID()
	}
	token, secrets, headers := s.Token, s.Secrets, s.Headers
	s.Headers = nil
	// 凭据不进 SQLite，也不参与版本摘要：轮换 Token 不会让已授权的工具失效。
	names := map[string]string{}
	values := map[string]string{credential.ServerTokenKey(s.ID): token, credential.ServerTokenKey(s.ID) + ":headers": httpclient.EncodeHeaders(headers)}
	for name, v := range secrets {
		names[name] = ""
		values[credential.ServerSecretKey(s.ID, name)] = v
	}
	if len(names) == 0 {
		names = nil
	}
	s.Token, s.Secrets = "", names
	s.Version = ""
	b, _ := json.Marshal(s)
	s.Version = identity.Digest(b)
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
	mcpclient.CloseSession(old)
	return s, nil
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
	err = mcpclient.FillServerTokens(&s, tokens)
	return s, err
}

// detach 在已持有 e.mu 时摘下会话。关闭会话要等子进程退出或连接收尾，
// 调用方必须把关闭放到锁外，避免占住全局锁。
func (e *Engine) detach(k string) *mcpclient.Connection {
	c := e.sessions[k]
	delete(e.sessions, k)
	return c
}

// session 在锁内取出会话指针，之后的调用都不再持有 e.mu。
func (e *Engine) session(k string) *mcpclient.Connection {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.sessions[k]
}

func (e *Engine) Disconnect(k string) {
	e.mu.Lock()
	old := e.detach(k)
	e.mu.Unlock()
	mcpclient.CloseSession(old)
}
func (e *Engine) RemoveServer(k string) error {
	e.mu.Lock()
	old := e.detach(k)
	e.mu.Unlock()
	mcpclient.CloseSession(old)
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
	live := make(map[string]*mcpclient.Connection, len(e.sessions))
	for k, c := range e.sessions {
		live[k] = c
	}
	e.mu.Unlock()
	out := []ServerView{}
	for _, s := range ss {
		if err := mcpclient.FillServerTokens(&s, tokens); err != nil {
			return nil, err
		}
		v := ServerView{Server: s}
		v.LastSuccess, _ = get[string](e, "last-connection", s.ID)
		if c := live[s.ID]; c != nil {
			v.Connected = true
			v.Tools = c.ToolList()
			v.LastSuccess = c.At
		}
		out = append(out, v)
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
	mcpclient.CloseSession(old)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c, err := mcpclient.Dial(ctx, s)
	if err != nil {
		return err
	}
	at := c.At
	if err := put(e.db, "last-connection", k, at); err != nil {
		c.Close()
		return err
	}
	// 握手期间配置可能被改过，版本对不上就丢弃这次连接。
	if latest, err := get[Server](e, "server", k); err != nil || latest.Version != s.Version {
		c.Close()
		return errors.New("服务器配置已变更，请重新连接")
	}
	// 并发连接同一服务时后来者覆盖先来者，被覆盖的会话同样在锁外关闭。
	e.mu.Lock()
	prev := e.sessions[k]
	e.sessions[k] = c
	e.mu.Unlock()
	mcpclient.CloseSession(prev)
	return nil
}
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
	id := mcpclient.GrantKey(project, k, name)
	if !allowed {
		return e.remove("grant", id)
	}
	s, err := get[Server](e, "server", k)
	if err != nil {
		return err
	}
	if c := e.session(k); c != nil && c.Version == s.Version {
		for _, t := range c.ToolList() {
			if t.Name == name {
				return put(e.db, "grant", id, Grant{Project: project, Server: k, Version: s.Version, Tool: name, Hash: t.Hash})
			}
		}
	}
	return errors.New("请先连接并刷新工具清单")
}
func (e *Engine) Call(ctx context.Context, g Grant, args map[string]any) (string, error) {
	current, err := get[Grant](e, "grant", mcpclient.GrantKey(g.Project, g.Server, g.Tool))
	if err != nil || current != g {
		return "", errors.New("工具授权已失效")
	}
	s, err := get[Server](e, "server", g.Server)
	if err != nil || s.Version != g.Version {
		return "", errors.New("服务器配置已变更")
	}
	c := e.session(g.Server)
	if c == nil || c.Version != g.Version {
		return "", errors.New("请先连接服务器")
	}
	// 刷新工具清单和发起调用都是网络往返，期间不持有 e.mu；会话被断开时调用自行失败。
	return c.Invoke(ctx, g, args)
}

func (e *Engine) CallTask(ctx context.Context, task, server, name string, args map[string]any) (string, error) {
	t, err := e.Task(task)
	if err != nil {
		return "", err
	}
	for _, g := range t.Tools {
		if g.Server == server && g.Tool == name {
			if _, err := e.db.Exec("INSERT INTO events(task,at,message) VALUES(?,?,?)", task, identity.Now(), "模型请求 MCP 工具 "+server+"/"+name); err != nil {
				return "", err
			}
			out, err := e.Call(ctx, g, args)
			msg := out
			if err != nil {
				msg = credential.Redact(err.Error())
			}
			_, saveErr := e.db.Exec("INSERT INTO events(task,at,message) VALUES(?,?,?)", task, identity.Now(), name+" · "+msg)
			e.changed(task)
			if err != nil {
				return "", err
			}
			return out, saveErr
		}
	}
	return "", errors.New("该工具未包含在此任务授权中")
}
