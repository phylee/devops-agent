package agent

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// 凭据集中保存在工作空间的 config/tokens.json（0600），不依赖 macOS 钥匙串。
// SQLite 里的对象只留配置本身：保存时把凭据拆出来，读出时再回填，
// 因此凭据不会进入数据库、任务快照、发布记录或模型上下文。

func (e *Engine) tokensPath() string { return filepath.Join(e.Dir, "config", "tokens.json") }

// loadTokens 读取凭据文件，调用方必须持有 e.tokenMu。
func (e *Engine) loadTokens() (map[string]string, error) {
	b, err := os.ReadFile(e.tokensPath())
	if errors.Is(err, os.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	if json.Unmarshal(b, &out) != nil {
		return nil, errors.New("凭据配置文件格式错误")
	}
	return out, e.recoverPlatform(out)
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
	for k := range all {
		if strings.HasPrefix(k, prefix) {
			delete(all, k)
		}
	}
	for k, v := range values {
		if v != "" {
			all[k] = v
		}
	}
	return writePrivateJSON(e.tokensPath(), all)
}

func serverTokenKey(id string) string              { return "server:" + id + ":token" }
func serverSecretKey(id, name string) string       { return "server:" + id + ":env:" + name }
func projectTokenKey(project, field string) string { return "project:" + project + ":" + field }
func connectionTokenKey(project, id string) string { return "project:" + project + ":connection:" + id }

// validSecret 限制凭据的长度和字符。控制字符会破坏 HTTP 头或环境变量，直接拒绝。
func validSecret(s string) error {
	if len(s) > 16384 {
		return errors.New("凭据过长")
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return errors.New("凭据不能包含控制字符")
		}
	}
	return nil
}
