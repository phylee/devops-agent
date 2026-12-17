package agent

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"time"

	"devops-agent/internal/credential"
	"devops-agent/internal/httpclient"
	"devops-agent/internal/identity"
	"devops-agent/internal/textutil"
)

func runEvidence(ctx context.Context, conn Connection, env Environment, check Check, evidenceID string, from, to time.Time) Evidence {
	ev := Evidence{
		ID: evidenceID, Check: check.ID, Title: check.Title, Kind: check.Kind,
		Source: conn.Kind, From: from.UTC().Format(time.RFC3339), To: to.UTC().Format(time.RFC3339),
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
			if !shaDigest.MatchString(d) {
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
			line.Line = credential.Redact(httpclient.MaskHeaders(line.Line, conn.Headers))
			if conn.Token != "" {
				line.Line = strings.ReplaceAll(line.Line, conn.Token, "[REDACTED]")
			}
			line.Level = credential.Redact(line.Level)
		}
		ev.lines = res.Lines
		ev.Samples = res.Total
		ev.Value = strconv.Itoa(res.Total)
		ev.Truncated = res.Truncated
		ev.Preview = logPreview(res.Lines)
		if res.Total == 0 {
			ev.Status = "empty"
			ev.Issues = []string{"窗口内没有匹配日志"}
		}
	}
	return ev
}

func (e *Engine) changeEvidence(ctx context.Context, project string, env Environment, check Check, conns map[string]Connection, from, to time.Time) Evidence {
	events := e.changeEvents(ctx, project, env, conns, from, to)
	ev := Evidence{
		ID: check.ID, Check: check.ID, Title: check.Title, Kind: "change", Source: "local",
		From: from.UTC().Format(time.RFC3339), To: to.UTC().Format(time.RFC3339),
		Status: "ok", Value: strconv.Itoa(len(events)), Samples: len(events),
		QueryHash: identity.Digest([]byte("change"))[:16],
	}
	if len(events) > 0 {
		lines := make([]string, 0, len(events))
		for _, ev := range events {
			if len(lines) >= 20 {
				break
			}
			lines = append(lines, ev.At+" "+ev.Kind+" "+ev.Title)
		}
		ev.Preview = textutil.CutText(credential.Redact(strings.Join(lines, "\n")), evidenceTextLimit)
	}
	return ev
}

func (e *Engine) changeEvents(ctx context.Context, project string, env Environment, conns map[string]Connection, from, to time.Time) []ChangeEvent {
	out := []ChangeEvent{}
	releases, _ := e.Releases(project)
	for _, r := range releases {
		if r.Environment != env.Name {
			continue
		}
		at := nonEmpty(r.Started, nonEmpty(r.Finished, r.AppliedAt))
		t, err := time.Parse(time.RFC3339, at)
		if err != nil || t.Before(from) || t.After(to) {
			continue
		}
		out = append(out, ChangeEvent{
			At: t.UTC().Format(time.RFC3339), Kind: "release",
			Title: r.Kind + " " + r.State + releaseOrigin(r),
			Ref:   nonEmpty(r.Digest, r.Image), URL: r.RunURL, Source: "local",
		})
	}
	for _, c := range conns {
		if c.Kind != "grafana" {
			continue
		}
		events, err := c.grafanaAnnotations(ctx, from, to)
		if err != nil {
			continue
		}
		out = append(out, events...)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At > out[j].At })
	if len(out) > 50 {
		out = out[:50]
	}
	return out
}

func releaseOrigin(r Release) string {
	if r.SourceRun == "" {
		return ""
	}
	return " · 来源构建 " + credential.Redact(r.SourceRun)
}

func relatedReleases(e *Engine, project string, env Environment, evs []Evidence) []string {
	digests := map[string]bool{}
	for _, ev := range evs {
		if ev.Kind == "version" && ev.Status == "ok" && ev.Value != "" {
			digests[ev.Value] = true
		}
	}
	out := []string{}
	releases, _ := e.Releases(project)
	for _, r := range releases {
		if r.Environment != env.Name {
			continue
		}
		if digests[r.Digest] || digests[r.Previous] || (r.Image != "" && digests[imageDigest(r.Image)]) {
			out = append(out, r.ID+" "+r.State+" "+nonEmpty(r.RunURL, r.Image))
		}
	}
	return out
}

func logPreview(lines []LogLine) string {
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
	return textutil.CutText(credential.Redact(strings.Join(out, "\n")), evidenceTextLimit)
}
