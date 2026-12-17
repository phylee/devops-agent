package httpclient

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"golang.org/x/net/http/httpguts"

	"devops-agent/internal/credential"
)

// User headers are single-valued. Reject ambiguous casing and transport-owned fields.
func ValidateHeaders(h map[string]string, token string) error {
	seen := make(map[string]bool, len(h))
	for name, value := range h {
		key := http.CanonicalHeaderKey(name)
		if !httpguts.ValidHeaderFieldName(name) || !httpguts.ValidHeaderFieldValue(value) || credential.ValidSecret(value) != nil {
			return errors.New("请求头名称或值无效")
		}
		switch key {
		case "Host", "Transfer-Encoding", "Content-Length", "Connection", "Cookie", "Proxy-Authorization", "Proxy-Connection", "Upgrade", "Trailer", "Te":
			return errors.New("不支持该请求头")
		}
		if seen[key] || key == "Authorization" && token != "" {
			return errors.New("请求头重复，请检查名称和认证配置")
		}
		seen[key] = true
	}
	return nil
}

func EncodeHeaders(headers map[string]string) string {
	if len(headers) == 0 {
		return ""
	}
	b, _ := json.Marshal(headers)
	return string(b)
}
func DecodeHeaders(raw, token string) (map[string]string, error) {
	if raw == "" {
		return nil, nil
	}
	var h map[string]string
	if json.Unmarshal([]byte(raw), &h) != nil || h == nil {
		return nil, errors.New("凭据文件中的请求头无效")
	}
	return h, ValidateHeaders(h, token)
}

func MaskHeaders(text string, headers map[string]string) string {
	for key, value := range headers {
		// Tenant and organization selectors often contain a single digit.
		// Replacing it globally would corrupt timestamps and status codes.
		switch http.CanonicalHeaderKey(key) {
		case "X-Scope-Orgid", "X-Grafana-Org-Id", "X-Tenant-Id", "Accept", "Content-Type", "User-Agent":
			continue
		}
		if value == "" {
			continue
		}
		text = strings.ReplaceAll(text, value, "[REDACTED]")
		if strings.EqualFold(key, "Authorization") {
			if _, secret, ok := strings.Cut(value, " "); ok && secret != "" {
				text = strings.ReplaceAll(text, secret, "[REDACTED]")
			}
		}
	}
	return text
}
