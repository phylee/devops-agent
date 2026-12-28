package agent

import (
	"devops-agent/internal/credential"
	"devops-agent/internal/textutil"
	"fmt"
	"strings"
)

type TurnStats struct {
	Requests, Calls, Input, Output int
	Millis                         int64
}

func stepMemory(steps []Step) string {
	var b strings.Builder
	for _, s := range steps[max(0, len(steps)-16):] {
		detail := s.Detail
		if s.Error != "" {
			detail = "失败 " + s.Error
		} else if s.Kind == "plan" || s.Kind == "run_command" || s.Kind == "tool" {
			detail += " " + textutil.CutText(s.Output, 600)
		}
		fmt.Fprintf(&b, "%s %s %s\n", s.Kind, textutil.CutText(s.Target, 180), detail)
	}
	return credential.Redact(b.String())
}
