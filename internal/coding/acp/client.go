package acp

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
	"syscall"
	"time"

	"devops-agent/internal/coding"
	"devops-agent/internal/credential"
	"devops-agent/internal/textutil"
)

type obj = map[string]any
type packet struct {
	ID             json.RawMessage
	Method         string
	Params, Result json.RawMessage
	Error          *struct {
		Code    int
		Message string
	}
}
type client struct {
	cmd     *exec.Cmd
	in      io.WriteCloser
	packets chan packet
	stop    chan struct{}
	seq     int
	err     error
}

func (r Runtime) start() (*client, error) {
	path, env, err := r.resolve()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(path, r.Args...)
	// Start outside the project; ACP sends the selected workspace in session/new.
	cmd.Dir, err = os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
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
	c := &client{cmd: cmd, in: in, packets: make(chan packet, 8), stop: make(chan struct{})}
	go c.read(out)
	return c, nil
}

func (c *client) read(out io.Reader) {
	defer close(c.packets)
	scanner := bufio.NewScanner(out)
	scanner.Buffer(make([]byte, 65536), 8<<20)
	for scanner.Scan() {
		var p packet
		if err := json.Unmarshal(scanner.Bytes(), &p); err != nil {
			c.err = fmt.Errorf("ACP 返回无效 JSON: %w", err)
			return
		}
		select {
		case c.packets <- p:
		case <-c.stop:
			return
		}
	}
	c.err = scanner.Err()
}

func (c *client) Close() {
	close(c.stop)
	c.in.Close()
	exited := make(chan struct{})
	go func() { c.cmd.Wait(); close(exited) }()
	select {
	case <-exited:
	case <-time.After(1500 * time.Millisecond):
		syscall.Kill(-c.cmd.Process.Pid, syscall.SIGKILL)
		<-exited
	}
}

func (c *client) write(msg obj) error {
	msg["jsonrpc"] = "2.0"
	if f, ok := c.in.(*os.File); ok {
		_ = f.SetWriteDeadline(time.Now().Add(3 * time.Second))
	}
	return json.NewEncoder(c.in).Encode(msg)
}

func clean(s string) string { return textutil.CutText(credential.Redact(s), 8192) }

// The agent may stream updates and ask for permission before answering a prompt.
func (c *client) call(ctx context.Context, method string, params obj, result any, handler func(packet) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.seq++
	if err := c.write(obj{"method": method, "id": c.seq, "params": params}); err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case p, ok := <-c.packets:
			if !ok {
				if c.err != nil {
					return c.err
				}
				return errors.New("ACP 进程已退出，请检查安装、Node.js 版本和登录配置")
			}
			if p.Method != "" {
				if handler != nil && (p.Method == "session/update" && len(p.ID) == 0 || p.Method == "session/request_permission" && len(p.ID) > 0) {
					if err := handler(p); err != nil {
						return err
					}
				} else if len(p.ID) > 0 {
					if err := c.write(obj{"id": p.ID, "error": obj{"code": -32601, "message": "Unsupported client method"}}); err != nil {
						return err
					}
				}
				continue
			}
			if string(p.ID) != strconv.Itoa(c.seq) {
				continue
			}
			if p.Error != nil {
				if p.Error.Code == -32000 {
					return fmt.Errorf("ACP 需要认证，请先在对应 Agent 中登录或配置凭据：%s", clean(p.Error.Message))
				}
				return fmt.Errorf("ACP %s (%d): %s", method, p.Error.Code, clean(p.Error.Message))
			}
			if result == nil {
				return nil
			}
			return json.Unmarshal(p.Result, result)
		}
	}
}

type handshake struct {
	ProtocolVersion   int
	AgentInfo         struct{ Name, Version string }
	AgentCapabilities struct {
		LoadSession         bool
		SessionCapabilities struct{ Resume, Close json.RawMessage }
	}
}

func (r Runtime) connect(ctx context.Context) (*client, handshake, error) {
	var h handshake
	c, err := r.start()
	if err != nil {
		return nil, h, err
	}
	err = c.call(ctx, "initialize", obj{"protocolVersion": 1, "clientCapabilities": obj{}, "clientInfo": obj{"name": "devops-agent", "version": "1.0.0"}}, &h, nil)
	if err == nil && h.ProtocolVersion != 1 {
		err = fmt.Errorf("不支持的 ACP 协议版本 %d", h.ProtocolVersion)
	}
	if err != nil {
		c.Close()
		return nil, h, err
	}
	return c, h, nil
}

func supports(v json.RawMessage) bool {
	return len(v) > 0 && string(v) != "null" && string(v) != "false"
}

func (h handshake) resumeMethod() string {
	if supports(h.AgentCapabilities.SessionCapabilities.Resume) {
		return "session/resume"
	}
	if h.AgentCapabilities.LoadSession {
		return "session/load"
	}
	return ""
}

type Info struct {
	Path, Version, Problem string
	Unavailable            bool
}

func (r Runtime) Detect(ctx context.Context) (v Info) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	c, h, err := r.connect(ctx)
	if err != nil {
		v.Problem = err.Error()
		v.Unavailable = true
		return
	}
	defer c.Close()
	v.Path = c.cmd.Path
	v.Version = h.AgentInfo.Name + " " + h.AgentInfo.Version
	if h.resumeMethod() == "" {
		v.Problem = "该 Agent 未声明会话恢复能力，仅支持单轮"
	}
	return
}

type session struct {
	*client
	id       string
	canClose bool
	models   []string
}
type sessionInfo struct {
	SessionID     string
	ConfigOptions []struct {
		ID, Category, Type string
		Options            []choice
	}
	Models *struct{ AvailableModels []struct{ ModelID string } }
}
type choice struct {
	Value   string
	Options []choice
}

func choices(options []choice) []string {
	var ids []string
	for _, o := range options {
		if o.Value != "" {
			ids = append(ids, o.Value)
		}
		ids = append(ids, choices(o.Options)...)
	}
	return ids
}

func (r Runtime) Open(ctx context.Context, o coding.Options) (coding.Session, error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	c, h, err := r.connect(ctx)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			c.Close()
		}
	}()
	method := "session/new"
	params := obj{"cwd": o.Project, "mcpServers": []any{}}
	if o.SessionID != "" {
		method = h.resumeMethod()
		if method == "" {
			return nil, errors.New("该 Agent 不支持恢复，请新建对话")
		}
		params["sessionId"] = o.SessionID
	}
	var info sessionInfo
	// Ignore session/load replay: the task store already owns displayed history.
	if err = c.call(ctx, method, params, &info, nil); err != nil {
		return nil, err
	}
	if info.SessionID == "" {
		info.SessionID = o.SessionID
	}
	if info.SessionID == "" || o.SessionID != "" && info.SessionID != o.SessionID {
		return nil, errors.New("ACP 会话 ID 缺失或不匹配")
	}
	s := &session{client: c, id: info.SessionID, canClose: supports(h.AgentCapabilities.SessionCapabilities.Close)}
	configID := ""
	for _, opt := range info.ConfigOptions {
		if opt.Category == "model" && opt.Type == "select" {
			configID = opt.ID
			s.models = choices(opt.Options)
			break
		}
	}
	if configID == "" && info.Models != nil {
		for _, m := range info.Models.AvailableModels {
			s.models = append(s.models, m.ModelID)
		}
	}
	if o.Model != "" {
		if configID != "" {
			err = c.call(ctx, "session/set_config_option", obj{"sessionId": s.id, "configId": configID, "value": o.Model}, nil, nil)
		} else if info.Models != nil {
			err = c.call(ctx, "session/set_model", obj{"sessionId": s.id, "modelId": o.Model}, nil, nil)
		} else {
			return nil, errors.New("该 ACP Agent 不支持切换模型")
		}
		if err != nil {
			return nil, err
		}
	}
	ok = true
	return s, nil
}

func (s *session) Close() {
	if s.canClose {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = s.call(ctx, "session/close", obj{"sessionId": s.id}, nil, nil)
	}
	s.client.Close()
}

// Probe opens an empty session only on explicit request. No prompt is sent.
func (r Runtime) Probe(ctx context.Context) (Info, []string, error) {
	info := r.Detect(ctx)
	if info.Unavailable {
		return info, nil, errors.New(info.Problem)
	}
	dir, err := os.MkdirTemp("", "devops-agent-probe-")
	if err != nil {
		return info, nil, err
	}
	defer os.RemoveAll(dir)
	project, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return info, nil, err
	}
	s, err := r.Open(ctx, coding.Options{Project: project})
	if err != nil {
		return info, nil, err
	}
	defer s.Close()
	return info, s.(*session).models, nil
}
