package agent

import (
	"errors"
	"sort"
	"strings"

	"devops-agent/internal/deploy"
	"devops-agent/internal/observe"
)

func (e *Engine) Observability(project string) (ObservabilityView, error) {
	p, err := e.Platform(project)
	if err != nil {
		return ObservabilityView{}, err
	}
	view := ObservabilityView{Revision: p.Revision, Connections: effectiveConnections(p), Environments: []ObservedEnvironment{}}
	for _, env := range p.Environments {
		if env.Name == "" {
			continue
		}
		view.Environments = append(view.Environments, ObservedEnvironment{
			Name: env.Name, Service: env.Service, WindowMinutes: env.WindowMinutes, Labels: env.Labels,
			Checks: effectiveChecks(p, env), Recovery: env.Recovery,
			AllowAgent: env.AllowAgent, AllowAdhoc: env.AllowAdhoc, Deploy: deploy.KubeDeploy(env),
		})
	}
	return view, nil
}

// SaveObservability 只更新观测连接与检查项，保留同一环境的发布目标。
func (e *Engine) SaveObservability(project string, in ObservabilityInput) error {
	return e.saveObservation(project, in, false)
}
func (e *Engine) SaveObservationDraft(project string, in ObservabilityInput) error {
	return e.saveObservation(project, in, true)
}
func (e *Engine) saveObservation(project string, in ObservabilityInput, check bool) error {
	e.platformMu.Lock()
	defer e.platformMu.Unlock()
	p, err := e.readPlatform(project)
	if err == nil && check && p.Revision != in.Revision {
		return errPlatformChanged
	}
	if err != nil {
		return err
	}
	if err := observe.ValidateConnections(in.Connections); err != nil {
		return err
	}
	p.Connections = in.Connections
	for _, item := range in.Environments {
		name := strings.TrimSpace(item.Name)
		if name == "" {
			return errors.New("观测环境缺少名称")
		}
		idx := -1
		for i := range p.Environments {
			if p.Environments[i].Name == name {
				idx = i
				break
			}
		}
		if idx < 0 {
			p.Environments = append(p.Environments, Environment{Name: name})
			idx = len(p.Environments) - 1
		}
		env := &p.Environments[idx]
		env.Service = strings.TrimSpace(item.Service)
		env.WindowMinutes = item.WindowMinutes
		env.Labels = item.Labels
		env.Checks = append([]Check(nil), item.Checks...)
		env.Recovery = append([]string(nil), item.Recovery...)
		env.AllowAgent = item.AllowAgent
		env.AllowAdhoc = item.AllowAdhoc
	}
	if err := validateObservability(p); err != nil {
		return err
	}
	return e.savePlatform(project, p)
}

func (e *Engine) Incidents(project string) ([]Incident, error) {
	vs, err := list[Incident](e, "incident")
	if err != nil {
		return nil, err
	}
	out := []Incident{}
	for _, v := range vs {
		if v.Project == project {
			out = append(out, v)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Started > out[j].Started })
	return out, nil
}

func (e *Engine) IncidentByID(id string) (Incident, error) {
	return get[Incident](e, "incident", id)
}
