package agent

import (
	"path/filepath"

	"devops-agent/internal/credential"
)

// 凭据集中保存在工作空间的 config/tokens.json（0600），不依赖 macOS 钥匙串。
// SQLite 里的对象只留配置本身：保存时把凭据拆出来，读出时再回填，
// 因此凭据不会进入数据库、任务快照、发布记录或模型上下文。

func (e *Engine) tokensPath() string { return filepath.Join(e.Dir, "config", "tokens.json") }

// loadTokens 读取凭据文件，调用方必须持有 e.tokenMu。
func (e *Engine) loadTokens() (map[string]string, error) {
	return credential.Load(e.tokensPath(), e.recoverPlatform)
}

func (e *Engine) readTokens() (map[string]string, error) {
	e.tokenMu.Lock()
	defer e.tokenMu.Unlock()
	return e.loadTokens()
}

// replaceTokens 用 values 替换 prefix 下的全部凭据：旧条目先清空，值为空的条目不写入。
// prefix 以分隔符结尾，只覆盖一个对象，不会误删其他项目或服务的凭据。
func (e *Engine) replaceTokens(prefix string, values map[string]string) error {
	e.tokenMu.Lock()
	defer e.tokenMu.Unlock()
	all, err := e.loadTokens()
	if err != nil {
		return err
	}
	return credential.Replace(e.tokensPath(), all, prefix, values)
}
