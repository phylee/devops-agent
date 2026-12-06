package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const maxLocalFiles = 2000

type Project struct {
	Path, Head, Changes string
	Files               []string
	Git                 bool
}
type Settings struct {
	HasAPIKey                        bool
	MaxSteps, Minutes, RetentionDays int
	ModelID, Endpoint, Model, KeyRef string
}
type limitBuffer struct {
	bytes.Buffer
	max int
}

func (b *limitBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if avail := b.max - b.Len(); avail > 0 {
		b.Buffer.Write(p[:min(avail, n)])
	}
	return n, nil
}
func run(ctx context.Context, dir string, input []byte, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Stdin = bytes.NewReader(input)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0", "LANG=en_US.UTF-8"}
	var out, stderr limitBuffer
	out.max = 2 << 20
	stderr.max = 16384
	cmd.Stdout = &out
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		return out.String(), fmt.Errorf("%s: %w %s", name, err, redact(stderr.String()))
	}
	if out.Len() == out.max {
		return "", errors.New("输出超过大小限制")
	}
	return out.String(), nil
}
func git(ctx context.Context, dir string, input []byte, args ...string) (string, error) {
	return run(ctx, dir, input, "git", append([]string{"-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false"}, args...)...)
}

// Inspect 校验并归一化一个本地目录。Git 仓库会额外读取基线、改动和已跟踪文件；
// 普通目录同样可用，只是没有版本状态，文件清单来自一次有上限的遍历。
func Inspect(path string) (Project, error) {
	ctx, c := context.WithTimeout(context.Background(), 15*time.Second)
	defer c()
	if strings.TrimSpace(path) == "" {
		return Project{}, errors.New("请选择目录")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return Project{}, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return Project{}, err
	}
	if !info.IsDir() {
		return Project{}, errors.New("只能添加目录")
	}
	p := Project{Path: abs}
	root, err := git(ctx, abs, nil, "rev-parse", "--show-toplevel")
	if err != nil || strings.TrimSpace(root) == "" {
		p.Files = localFiles(abs)
		return p, nil
	}
	p.Path, p.Git = strings.TrimSpace(root), true
	if head, e := git(ctx, p.Path, nil, "rev-parse", "--verify", "HEAD"); e == nil {
		p.Head = strings.TrimSpace(head)
	}
	if changes, e := git(ctx, p.Path, nil, "status", "--short"); e == nil {
		p.Changes = changes
	}
	if files, e := git(ctx, p.Path, nil, "ls-files", "-z"); e == nil {
		for _, f := range strings.Split(files, "\x00") {
			if safePath(f) {
				p.Files = append(p.Files, f)
			}
		}
	}
	return p, nil
}

// localFiles 列出普通目录中的相对路径，跳过隐藏目录、依赖与构建产物，避免遍历过深。
func localFiles(dir string) []string {
	files := []string{}
	visited := 0
	filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, relErr := filepath.Rel(dir, path)
		if relErr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if rel == "." {
			return nil
		}
		visited++
		if visited > 4000 {
			return fs.SkipAll
		}
		if d.IsDir() {
			if strings.HasPrefix(d.Name(), ".") || skippedTreeDirs[d.Name()] {
				return fs.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 || !safePath(rel) {
			return nil
		}
		files = append(files, rel)
		if len(files) >= maxLocalFiles {
			return fs.SkipAll
		}
		return nil
	})
	return files
}
func safePath(s string) bool {
	if !filepath.IsLocal(s) || filepath.Clean(s) != s || s == "." {
		return false
	}
	for _, part := range strings.Split(strings.ToLower(s), "/") {
		if part == ".git" || part == ".aws" || part == ".ssh" || part == ".npmrc" || part == ".netrc" || part == "id_rsa" || part == "credentials.json" || part == ".env" || strings.HasPrefix(part, ".env.") || strings.HasSuffix(part, ".pem") || strings.HasSuffix(part, ".key") {
			return false
		}
	}
	return true
}

var secrets = regexp.MustCompile(`(?i)(bearer\s+|(?:api[_-]?key|password|token|secret)\s*[:=]\s*["']?)[^\s"',;]+`)

func redact(s string) string { return secrets.ReplaceAllString(s, "${1}[REDACTED]") }
func validateEndpoint(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("端点 URL 无效")
	}
	local := u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback()
	if u.Scheme != "https" && !(local && u.Scheme == "http") {
		return errors.New("远程端点必须使用 HTTPS")
	}
	return nil
}
func key(ctx context.Context, ref string) (string, error) {
	if ref == "" {
		return "", nil
	}
	s, err := run(ctx, "", nil, "/usr/bin/security", "find-generic-password", "-s", ref, "-w")
	return strings.TrimSuffix(s, "\n"), err
}
