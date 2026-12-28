// Package codex speaks the local Codex App Server JSONL protocol over stdio.
package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"devops-agent/internal/credential"
	"devops-agent/internal/textutil"
)

type object = map[string]any
type packet struct {
	ID             json.RawMessage
	Method         string
	Params, Result json.RawMessage
	Error          *struct{ Message string }
}
type client struct {
	cmd      *exec.Cmd
	in       io.WriteCloser
	messages chan packet
	stop     chan struct{}
	seq      int
	readErr  error
	pending  []packet
}

func (r Runtime) Path() (string, error) {
	if r.Command != "" {
		if !filepath.IsAbs(r.Command) {
			return "", errors.New("Codex 需要绝对路径")
		}
		return exec.LookPath(r.Command)
	}
	home, _ := os.UserHomeDir()
	for _, path := range []string{"codex", filepath.Join(home, ".local/bin/codex"), "/opt/homebrew/bin/codex", "/usr/local/bin/codex"} {
		if p, err := exec.LookPath(path); err == nil && filepath.IsAbs(p) {
			return p, nil
		}
	}
	return "", errors.New("未找到 Codex CLI，请安装后重试")
}

func environment(path string) []string {
	var env []string

	for _, k := range []string{"HOME", "USER", "LOGNAME", "LANG", "TMPDIR", "SHELL", "CODEX_HOME", "OPENAI_API_KEY", "CODEX_API_KEY", "HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "no_proxy", "all_proxy", "SSL_CERT_FILE"} {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	env = append(env, "PATH="+filepath.Dir(path)+":"+os.Getenv("PATH")+":/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin")
	return env
}
func (r Runtime) connect(ctx context.Context) (*client, error) {
	path, err := r.Path()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(path, "app-server")
	cmd.Dir, _ = os.UserHomeDir()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Env = environment(path)
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	c := &client{cmd: cmd, in: in, messages: make(chan packet, 32), stop: make(chan struct{})}
	go c.read(out)
	setup, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	_, err = c.call(setup, "initialize", object{"clientInfo": object{"name": "devops_agent", "title": "DevOps Agent", "version": "1.0.0"}, "capabilities": object{"experimentalApi": false}})
	if err == nil {
		err = c.write(setup, object{"method": "initialized"})
	}
	if err != nil {
		c.Close()
		return nil, fmt.Errorf("Codex 初始化失败: %w", err)
	}
	return c, nil
}
func (c *client) read(r io.Reader) {
	defer close(c.messages)
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 65536), 16<<20)
	for sc.Scan() {
		var p packet
		if err := json.Unmarshal(sc.Bytes(), &p); err != nil {
			c.readErr = err
			return
		}
		select {
		case c.messages <- p:
		case <-c.stop:
			return
		}
	}
	c.readErr = sc.Err()
}
func (c *client) Close() {
	close(c.stop)
	c.in.Close()
	done := make(chan struct{})
	go func() { c.cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(1500 * time.Millisecond):
		syscall.Kill(-c.cmd.Process.Pid, syscall.SIGKILL)
		<-done
	}
}
func (c *client) write(ctx context.Context, msg object) error {
	if f, ok := c.in.(*os.File); ok {
		_ = f.SetWriteDeadline(time.Now().Add(5 * time.Second))
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return json.NewEncoder(c.in).Encode(msg)
}
func (c *client) next(ctx context.Context) (packet, error) {
	select {
	case <-ctx.Done():
		return packet{}, ctx.Err()
	case p, ok := <-c.messages:
		if !ok {
			if c.readErr != nil {
				return p, fmt.Errorf("Codex 协议错误: %w", c.readErr)
			}
			return p, errors.New("Codex 已退出，请检查版本、登录状态及配置")
		}
		return p, nil
	}
}
func (c *client) call(ctx context.Context, method string, params object) (json.RawMessage, error) {
	c.seq++
	if err := c.write(ctx, object{"id": c.seq, "method": method, "params": params}); err != nil {
		return nil, err
	}
	for {
		p, err := c.next(ctx)
		if err != nil {
			return nil, err
		}
		if p.Method != "" {
			if len(p.ID) > 0 {
				if err = c.reject(ctx, p); err != nil {
					return nil, err
				}
			} else if method == "turn/start" && len(c.pending) < 256 {
				c.pending = append(c.pending, p)
			}
			continue
		}
		if string(p.ID) != strconv.Itoa(c.seq) {
			continue
		}
		if p.Error != nil {
			return nil, fmt.Errorf("Codex %s: %s", method, clean(p.Error.Message))
		}
		return p.Result, nil
	}
}
func (c *client) reject(ctx context.Context, p packet) error {
	return c.write(ctx, object{"id": p.ID, "error": object{"code": -32601, "message": "Unsupported client request"}})
}
func clean(s string) string { return textutil.CutText(credential.Redact(strings.TrimSpace(s)), 8192) }

type Info struct {
	Path, Version, Account, Problem string
	Models                          []string
}

func (r Runtime) Detect(ctx context.Context) (info Info) {
	path, err := r.Path()
	if err != nil {
		info.Problem = err.Error()
		return
	}
	info.Path = path
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	version := exec.CommandContext(ctx, path, "--version")
	version.Env = environment(path)
	if b, err := version.Output(); err == nil {
		info.Version = clean(string(b))
	}
	c, err := r.connect(ctx)
	if err != nil {
		info.Problem = err.Error()
		return
	}
	defer c.Close()
	raw, err := c.call(ctx, "account/read", object{"refreshToken": false})
	var account struct {
		Account            *struct{ Type string }
		RequiresOpenaiAuth bool
	}
	if err != nil {
		info.Problem = err.Error()
		return
	}
	if err = json.Unmarshal(raw, &account); err != nil {
		info.Problem = err.Error()
		return
	}
	if account.Account != nil {
		info.Account = account.Account.Type
	} else if account.RequiresOpenaiAuth {
		info.Problem = "请先在终端运行 codex login"
		return
	} else {
		info.Account = "本地配置"
	}
	raw, err = c.call(ctx, "model/list", object{"limit": 100})
	var models struct {
		Data []struct {
			ID, Model string
			Hidden    bool
		}
	}
	if err != nil {
		info.Problem = err.Error()
		return
	}
	if err = json.Unmarshal(raw, &models); err != nil {
		info.Problem = err.Error()
		return
	}
	for _, m := range models.Data {
		if m.Model == "" {
			m.Model = m.ID
		}
		if !m.Hidden && m.Model != "" {
			info.Models = append(info.Models, m.Model)
		}
	}
	return
}
