package agent

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"devops-agent/internal/identity"
	"devops-agent/internal/observe"
)

func (e *Engine) Investigate(project, name string) (Incident, error) {
	return e.investigate(context.Background(), project, name)
}
func (e *Engine) investigate(parent context.Context, project, name string) (Incident, error) {
	p, err := e.Platform(project)
	if err != nil {
		return Incident{}, err
	}
	env, err := p.environment(name)
	if err != nil {
		return Incident{}, err
	}
	checks := effectiveChecks(p, env)
	if len(checks) == 0 {
		return Incident{}, errors.New("该环境未配置检查项，请使用智能排查")
	}
	conns := map[string]Connection{}
	for _, c := range effectiveConnections(p) {
		if _, ok := conns[c.ID]; ok {
			return Incident{}, fmt.Errorf("连接 ID 冲突: %s", c.ID)
		}
		conns[c.ID] = c
	}
	ctx, cancel := context.WithTimeout(parent, 2*time.Minute)
	defer cancel()
	return e.collectIncident(ctx, project, env, checks, conns, false, "")
}

func (e *Engine) collectIncident(ctx context.Context, project string, env Environment, checks []Check, conns map[string]Connection, quick bool, question string) (Incident, error) {
	at := time.Now().UTC()
	evs, bases := e.collectBatch(ctx, project, env, checks, conns, quick, at)
	return e.finishIncident(ctx, project, env, checks, conns, quick, question, at, evs, bases, nil)
}

func (e *Engine) collectBatch(ctx context.Context, project string, env Environment, checks []Check, conns map[string]Connection, quick bool, at time.Time) ([]Evidence, map[string]Evidence) {
	window := time.Duration(env.WindowMinutes) * time.Minute

	type outcome struct {
		ev   Evidence
		base *Evidence
	}
	out := make([]outcome, len(checks))
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i := range checks {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			check := checks[i]
			if check.Kind == "change" {
				ev := e.changeEvidence(ctx, project, env, check, conns, at.Add(-6*time.Hour), at)
				out[i] = outcome{ev: ev}
				return
			}
			conn, ok := conns[check.Connection]
			if !ok {
				ev := Evidence{ID: check.ID, Check: check.ID, Title: check.Title, Kind: check.Kind, Status: "error", Issues: []string{"连接未登记: " + check.Connection}}
				out[i] = outcome{ev: ev}
				return
			}
			ev := observe.RunEvidence(ctx, conn, env, check, check.ID, at.Add(-window), at)
			var base *Evidence
			if check.Compare == "baseline" {
				b := observe.RunEvidence(ctx, conn, env, check, check.ID+".baseline", at.Add(-2*window), at.Add(-window))
				base = &b
			}
			out[i] = outcome{ev: ev, base: base}
		}(i)
	}
	wg.Wait()

	evs := make([]Evidence, 0, len(checks))
	bases := map[string]Evidence{}
	for i := range out {
		ev := out[i].ev
		if ev.ID == "" {
			ev.ID = checks[i].ID
			ev.Check = checks[i].ID
			ev.Title = checks[i].Title
			ev.Kind = checks[i].Kind
		}
		if checks[i].Kind == "log" {
			ev.SummarizeLogs(out[i].base)
		}
		if quick {
			if base := out[i].base; base != nil && base.Status == "ok" {
				ev.Baseline = base.Value
			}
			if ev.Status == "error" {
				ev.Issues = []string{"查询未成功，请核对数据源权限、标签和字段映射"}
			}
		}
		evs = append(evs, ev)
		if quick && out[i].base != nil && out[i].base.Status == "error" {
			out[i].base.Issues = []string{"基线查询失败"}
		}
		if out[i].base != nil {
			bases[checks[i].ID] = *out[i].base
		}
	}
	return evs, bases
}

func (e *Engine) finishIncident(ctx context.Context, project string, env Environment, checks []Check, conns map[string]Connection, quick bool, question string, at time.Time, evs []Evidence, bases map[string]Evidence, notes []string) (Incident, error) {
	findings, degraded, missing, recovered := observe.BuildFindings(env, checks, evs, bases)
	verdict := "healthy"
	switch {
	case degraded:
		verdict = "degraded"
	case missing:
		verdict = "unknown"
	case recovered:
		verdict = "recovered"
	}
	incident := Incident{
		ID: identity.NewID(), Project: project, Environment: env.Name, Service: env.Service,
		Started: at.Format(time.RFC3339), Finished: time.Now().UTC().Format(time.RFC3339),
		WindowMinutes: env.WindowMinutes, Verdict: verdict,
		Findings: findings, Evidence: evs, NextChecks: observe.NextChecks(checks, evs, bases, degraded, missing, recovered),
	}
	if quick {
		incident.Question = question
		incident.NextChecks = append(notes, incident.NextChecks...)
		// Exploratory queries cannot establish a clean bill of health.
		if !degraded {
			incident.Verdict = "unknown"
			incident.NextChecks = append(incident.NextChecks, "临时查询仅用于取证，不能替代健康检查。")
		}
		conns = nil // Only local deployment records belong in this scoped timeline.
	}
	incident.Summary = observe.IncidentSummary(incident)
	if quick && incident.Verdict == "unknown" {
		n := 0
		for _, ev := range evs {
			if ev.Status == "ok" {
				n++
			}
		}
		incident.Summary = fmt.Sprintf("%s · %s，%d/%d 项取得样本，仅供诊断参考", env.Name, env.Service, n, len(evs))
	}
	incident.Timeline = e.changeEvents(ctx, project, env, conns, at.Add(-6*time.Hour), at)
	incident.RelatedReleases = relatedReleases(e, project, env, evs)
	if incident.Timeline == nil {
		incident.Timeline = []ChangeEvent{}
	}
	if incident.Findings == nil {
		incident.Findings = []Finding{}
	}
	if incident.Evidence == nil {
		incident.Evidence = []Evidence{}
	}
	if incident.NextChecks == nil {
		incident.NextChecks = []string{}
	}
	if incident.RelatedReleases == nil {
		incident.RelatedReleases = []string{}
	}
	return incident, put(e.db, "incident", incident.ID, incident)
}
