package builtin

import (
	"bytes"
	"context"
	"devops-agent/internal/credential"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

type Command struct {
	Argv           []string
	TimeoutSeconds int
}

func (c Command) Preview(project string) (string, error) {
	b, err := json.Marshal(c.Argv)
	if err != nil || len(c.Argv) == 0 || c.Argv[0] == "" || len(b) > 8192 || strings.Contains(string(b), "\\u0000") || c.TimeoutSeconds < 0 || c.TimeoutSeconds > 600 {
		return "", errors.New("命令参数无效，超时上限 600 秒")
	}
	return fmt.Sprintf("目录 %s\n参数 %s\n命令以当前用户权限运行，可能访问网络或修改项目之外的文件。命令改动不支持自动撤销。", project, b), nil
}

type output struct {
	buf    bytes.Buffer
	last   time.Time
	update func(string)
}

func (o *output) Write(b []byte) (int, error) {
	if n := 32768 - o.buf.Len(); n > 0 {
		o.buf.Write(b[:min(n, len(b))])
	}
	if time.Since(o.last) > 350*time.Millisecond && o.update != nil {
		o.last = time.Now()
		o.update(credential.Redact(o.buf.String()))
	}
	return len(b), nil
}
func (c Command) Run(ctx context.Context, dir string, update func(string)) (string, error) {
	if _, err := c.Preview(dir); err != nil {
		return "", err
	}
	if c.TimeoutSeconds == 0 {
		c.TimeoutSeconds = 120
	}
	ctx, stop := context.WithTimeout(ctx, time.Duration(c.TimeoutSeconds)*time.Second)
	defer stop()
	cmd := exec.CommandContext(ctx, c.Argv[0], c.Argv[1:]...)
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	for _, k := range []string{"HOME", "PATH", "LANG", "TMPDIR", "USER", "GOPATH", "GOROOT", "JAVA_HOME"} {
		if v, ok := os.LookupEnv(k); ok {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
	}
	cmd.Env = append(cmd.Env, "CI=1", "GIT_TERMINAL_PROMPT=0")
	out := &output{update: update}
	cmd.Stdout = out
	cmd.Stderr = out
	err := cmd.Run()
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	text := credential.Redact(out.buf.String())
	if out.buf.Len() == 32768 {
		text += "\n…输出已截断"
	}
	return fmt.Sprintf("exit %d\n%s", cmd.ProcessState.ExitCode(), text), err
}
func Verification(root *os.Root) []string {
	for _, v := range []struct {
		file string
		argv []string
	}{
		{"Makefile", []string{"make", "check"}}, {"go.mod", []string{"go", "test", "./..."}}, {"Cargo.toml", []string{"cargo", "test"}}, {"pom.xml", []string{"mvn", "test"}}, {"build.gradle", []string{"gradle", "test"}}, {"pyproject.toml", []string{"python3", "-m", "pytest"}}, {"package.json", []string{"npm", "test"}},
	} {
		info, err := root.Lstat(v.file)
		if err != nil || !info.Mode().IsRegular() || info.Size() > 512<<10 {
			continue
		}
		if v.file == "Makefile" {
			b, _ := root.ReadFile(v.file)
			if !strings.Contains("\n"+string(b), "\ncheck:") {
				continue
			}
		}
		if v.file == "package.json" {
			var p struct{ Scripts map[string]string }
			b, _ := root.ReadFile(v.file)
			if json.Unmarshal(b, &p) != nil {
				continue
			}
			for _, k := range []string{"typecheck", "test", "build", "lint"} {
				if p.Scripts[k] != "" {
					manager := "npm"
					if _, err = root.Stat("bun.lock"); err == nil {
						manager = "bun"
					} else if _, err = root.Stat("pnpm-lock.yaml"); err == nil {
						manager = "pnpm"
					}
					return []string{manager, "run", k}
				}
			}
			continue
		}
		return v.argv
	}
	return nil
}
