package credential

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
)

func Load(path string, recoverPending func(map[string]string) error) (map[string]string, error) {
	b, err := os.ReadFile(path)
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
	return out, recoverPending(out)
}
func Replace(path string, all map[string]string, prefix string, values map[string]string) error {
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
	return WritePrivateJSON(path, all)
}

func ServerTokenKey(id string) string              { return "server:" + id + ":token" }
func ServerSecretKey(id, name string) string       { return "server:" + id + ":env:" + name }
func ProjectTokenKey(project, field string) string { return "project:" + project + ":" + field }
func ConnectionTokenKey(project, id string) string { return "project:" + project + ":connection:" + id }

// validSecret 限制凭据的长度和字符。控制字符会破坏 HTTP 头或环境变量，直接拒绝。
func ValidSecret(s string) error {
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
