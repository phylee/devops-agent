package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"devops-agent/internal/credential"
	"devops-agent/internal/httpclient"
	"devops-agent/internal/identity"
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
type Connection struct {
	session *mcp.ClientSession
	Version string
	headers map[string]string
	// tools 是最近一次发现的工具清单。刷新和读取都通过原子指针完成，
	// 这样 tools/list 的网络往返不会挡住读取清单的界面。
	tools atomic.Pointer[[]Tool]
	At    string
}

func (c *Connection) Close() { c.session.Close() }

// toolList 返回工具清单的副本，调用方可以随意持有和修改。
func (c *Connection) ToolList() []Tool {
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

// fillServerTokens 把凭据文件里的值回填到从 SQLite 读出的服务配置。
func FillServerTokens(s *Server, tokens map[string]string) error {
	s.Token = tokens[credential.ServerTokenKey(s.ID)]
	for name := range s.Secrets {
		s.Secrets[name] = tokens[credential.ServerSecretKey(s.ID, name)]
	}
	h, err := httpclient.DecodeHeaders(tokens[credential.ServerTokenKey(s.ID)+":headers"], s.Token)
	s.Headers = h
	return err
}

func CloseSession(c *Connection) {
	if c != nil {
		c.Close()
	}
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
		out = append(out, Tool{t.Name, t.Description, identity.Digest(schema), schema})
		if len(out) > 1000 {
			return nil, errors.New("工具数量超出限制")
		}
	}
	return out, nil
}
func GrantKey(p, s, t string) string {
	b, _ := json.Marshal([]string{p, s, t})
	return identity.Digest(b)
}
func (c *Connection) Invoke(ctx context.Context, g Grant, args map[string]any) (string, error) {
	tools, err := discover(ctx, c.session)
	if err != nil {
		return "", errors.New(credential.Redact(httpclient.MaskHeaders(err.Error(), c.headers)))
	}
	c.tools.Store(&tools)
	for _, t := range tools {
		if t.Name == g.Tool && t.Hash == g.Hash {
			r, err := c.session.CallTool(ctx, &mcp.CallToolParams{Name: g.Tool, Arguments: args})
			if err != nil {
				return "", errors.New(credential.Redact(httpclient.MaskHeaders(err.Error(), c.headers)))
			}
			data, err := json.Marshal(r.Content)
			if len(data) > 65536 {
				return "", errors.New("结果超过 64 KiB")
			}
			if r.IsError {
				return "", errors.New(credential.Redact(httpclient.MaskHeaders(string(data), c.headers)))
			}
			return credential.Redact(httpclient.MaskHeaders(string(data), c.headers)), err
		}
	}
	return "", errors.New("工具定义已改变，请重新授权")
}

func Dial(ctx context.Context, s Server) (*Connection, error) {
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
				return nil, fmt.Errorf("环境变量 %s 未填写 Token", name)
			}
			cmd.Env = append(cmd.Env, name+"="+v)
		}
		tr = &mcp.CommandTransport{Command: cmd, TerminateDuration: time.Second}
	} else {
		tr = &mcp.StreamableClientTransport{Endpoint: s.URL, HTTPClient: &http.Client{Transport: authTransport{s.Token, s.Headers}, CheckRedirect: httpclient.NoRedirect}, MaxRetries: -1}
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "devops-agent", Version: "0.1"}, nil).Connect(ctx, tr, nil)
	if err != nil {
		return nil, fmt.Errorf("连接失败: %s", credential.Redact(httpclient.MaskHeaders(err.Error(), s.Headers)))
	}
	tools, err := discover(ctx, session)
	if err != nil {
		session.Close()
		return nil, errors.New(credential.Redact(httpclient.MaskHeaders(err.Error(), s.Headers)))
	}
	c := &Connection{session: session, Version: s.Version, At: identity.Now(), headers: s.Headers}
	c.tools.Store(&tools)
	return c, nil
}
