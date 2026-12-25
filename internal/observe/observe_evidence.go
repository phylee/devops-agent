package observe

import (
	"context"
	"strconv"
	"strings"
	"time"

	"devops-agent/internal/credential"
	"devops-agent/internal/httpclient"
	"devops-agent/internal/identity"
	"devops-agent/internal/textutil"
)

func RunEvidence(ctx context.Context, conn Source, env Environment, check Check, evidenceID string, from, to time.Time) Evidence {
	ev := Evidence{
		ID: evidenceID, Check: check.ID, Title: check.Title, Kind: check.Kind,
		Source: conn.SourceKind(), From: from.UTC().Format(time.RFC3339), To: to.UTC().Format(time.RFC3339),
		Query: textutil.CutText(check.Query, 2048), QueryHash: identity.Digest([]byte(check.Query))[:16], Status: "ok",
	}
	qctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	switch check.Kind {
	case "metric", "version":
		value, labels, samples, err := conn.Metric(qctx, check, env, from, to)
		if err != nil {
			ev.Status = "error"
			ev.Issues = []string{err.Error()}
			return ev
		}
		ev.Samples = samples
		if samples == 0 {
			ev.Status = "empty"
			ev.Issues = []string{"查询没有返回样本"}
			return ev
		}
		if check.Kind == "version" {
			d := labels["digest"]
			if !identity.SHADigest.MatchString(d) {
				ev.Status = "error"
				ev.Issues = []string{"查询结果缺少有效 digest 标签"}
				return ev
			}
			ev.Value = d
			ev.Samples = 1
			return ev
		}
		ev.Value = strconv.FormatFloat(value, 'f', -1, 64)
		ev.Unit = check.Unit
	case "log":
		res, err := conn.Logs(qctx, check, env, from, to)
		if err != nil {
			ev.Status = "error"
			ev.Issues = []string{err.Error()}
			return ev
		}
		for i := range res.Lines {
			line := &res.Lines[i]
			line.Line = conn.RedactLog(line.Line)
			line.Level = credential.Redact(line.Level)
		}
		ev.lines = res.Lines
		ev.Samples = res.Total
		ev.Value = strconv.Itoa(res.Total)
		ev.Truncated = res.Truncated
		ev.Preview = LogPreview(res.Lines)
		if res.Total == 0 {
			ev.Status = "empty"
			ev.Issues = []string{"窗口内没有匹配日志"}
		}
	}
	return ev
}

func LogPreview(lines []LogLine) string {
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		if len(out) >= 20 {
			break
		}
		parts := []string{}
		if l.At != "" {
			parts = append(parts, l.At)
		}
		if l.Level != "" {
			parts = append(parts, "["+l.Level+"]")
		}
		parts = append(parts, l.Line)
		out = append(out, strings.Join(parts, " "))
	}
	return textutil.CutText(credential.Redact(strings.Join(out, "\n")), EvidenceTextLimit)
}

func (c Connection) RedactLog(line string) string {
	line = credential.Redact(httpclient.MaskHeaders(line, c.Headers))
	if c.Token != "" {
		line = strings.ReplaceAll(line, c.Token, "[REDACTED]")
	}
	return line
}

func (ev *Evidence) SummarizeLogs(base *Evidence) {
	var baseline []LogLine
	if base != nil {
		baseline = base.lines
	}
	ev.Signatures = LogSignatures(ev.lines, baseline)
	if ev.Preview == "" && len(ev.lines) > 0 {
		ev.Preview = LogPreview(ev.lines)
	}
}
