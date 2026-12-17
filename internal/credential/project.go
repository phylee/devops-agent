package credential

import (
	"regexp"
)

var secrets = regexp.MustCompile(`(?i)(bearer\s+|(?:api[_-]?key|password|token|secret)\s*[:=]\s*["']?)[^\s"',;]+`)

func Redact(s string) string { return secrets.ReplaceAllString(s, "${1}[REDACTED]") }
