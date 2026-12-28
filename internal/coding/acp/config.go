// Package acp implements the Agent Client Protocol v1 over local JSON-RPC stdio.
package acp

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"devops-agent/internal/coding"
)

type Runtime struct {
	ID, Name, Command string
	Args              []string
	dir               string
}

func (r Runtime) Capabilities() coding.Capabilities {
	return coding.Capabilities{Streaming: true, Resume: true, Approvals: true, FileChanges: true, Models: true}
}

func (r Runtime) resolve() (string, []string, error) {
	home, _ := os.UserHomeDir()
	bins := []string{filepath.Join(r.dir, "agents/runtime/node_modules/.bin"), filepath.Join(r.dir, "agents/node_modules/.bin"), filepath.Join(home, ".local/bin"), "/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/bin"}
	nodes, _ := filepath.Glob(filepath.Join(home, ".nvm/versions/node/v*/bin"))
	slices.SortFunc(nodes, func(a, b string) int { return strings.Compare(b, a) })
	bins = append(bins, nodes...)
	for _, p := range filepath.SplitList(os.Getenv("PATH")) {
		if filepath.IsAbs(p) {
			bins = append(bins, p)
		}
	}
	find := func(name string) string {
		if filepath.IsAbs(name) {
			p, _ := exec.LookPath(name)
			return p
		}
		for _, b := range bins {
			if filepath.IsAbs(b) {
				if p, err := exec.LookPath(filepath.Join(b, name)); err == nil {
					return p
				}
			}
		}
		return ""
	}
	path := find(r.Command)
	if path == "" {
		return "", nil, fmt.Errorf("未找到 %s，请检查安装路径", r.Command)
	}
	env := []string{"PATH=" + strings.Join(append([]string{filepath.Dir(path)}, bins...), ":")}
	keys := []string{"HOME", "USER", "LANG", "SHELL", "TMPDIR", "HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "ALL_PROXY", "https_proxy", "http_proxy", "no_proxy", "all_proxy", "SSL_CERT_FILE", "NODE_EXTRA_CA_CERTS"}
	switch r.ID {
	case "claude":
		keys = append(keys, "ANTHROPIC_API_KEY", "ANTHROPIC_BASE_URL", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CONFIG_DIR")
	case "deepseek":
		keys = append(keys, "DEEPSEEK_API_KEY", "DSH_HOME")
	}
	for _, k := range keys {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return path, env, nil
}

// WithDir attaches the private installation directory to a stored agent definition.
func (r Runtime) WithDir(dir string) Runtime { r.dir = dir; return r }
func (r Runtime) Path() (string, error)      { path, _, err := r.resolve(); return path, err }
