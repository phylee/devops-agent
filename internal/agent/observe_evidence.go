package agent

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"time"

	"devops-agent/internal/credential"
	"devops-agent/internal/deploy"
	"devops-agent/internal/identity"
	"devops-agent/internal/observe"
	"devops-agent/internal/textutil"
)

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
		ev.Preview = textutil.CutText(credential.Redact(strings.Join(lines, "\n")), observe.EvidenceTextLimit)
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
		at := deploy.NonEmpty(r.Started, deploy.NonEmpty(r.Finished, r.AppliedAt))
		t, err := time.Parse(time.RFC3339, at)
		if err != nil || t.Before(from) || t.After(to) {
			continue
		}
		out = append(out, ChangeEvent{
			At: t.UTC().Format(time.RFC3339), Kind: "release",
			Title: r.Kind + " " + r.State + releaseOrigin(r),
			Ref:   deploy.NonEmpty(r.Digest, r.Image), URL: r.RunURL, Source: "local",
		})
	}
	for _, c := range conns {
		events, err := c.Changes(ctx, from, to)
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
		if digests[r.Digest] || digests[r.Previous] || (r.Image != "" && digests[deploy.ImageDigest(r.Image)]) {
			out = append(out, r.ID+" "+r.State+" "+deploy.NonEmpty(r.RunURL, r.Image))
		}
	}
	return out
}
