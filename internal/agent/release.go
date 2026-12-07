package agent

import (
	"encoding/json"
	"errors"
)

type ResourceApply struct {
	Resource, State, Problem string
}

type Release struct {
	Resources                                                                                                                                             []ResourceApply
	PreviousImages                                                                                                                                        []string
	ManifestSnapshot                                                                                                                                      []manifestFile
	ImageOverride                                                                                                                                         string
	ID, Project, Kind, Environment, Workflow, Ref, Digest, Previous, SourceSHA, SourceRun, State, Expires, PolicyHash, RunURL, Problem, Started, Finished string
	RemoteID                                                                                                                                              int64
	Queue                                                                                                                                                 string
	Health                                                                                                                                                Observation
	Backend, Mode, Namespace, WorkloadKind, Workload, Container                                                                                           string
	Image, PreviousImage, PreviousDigest                                                                                                                  string
	Manifests                                                                                                                                             []string
	ManifestCommit, ManifestHash, PlanHash, KubeContext, Cluster, AppliedAt                                                                               string
	Targets                                                                                                                                               []workloadRef
	TargetImages                                                                                                                                          []string
	Rollout                                                                                                                                               WorkloadStatus
}

func hashValue(v any) string { b, _ := json.Marshal(v); return digest(b) }
func (e *Engine) Releases(project string) ([]Release, error) {
	vs, err := list[Release](e, "release")
	out := []Release{}
	for _, v := range vs {
		if v.Project == project {
			out = append(out, v)
		}
	}
	return out, err
}
func (e *Engine) PrepareRelease(project, name, kind, source, image string) (Release, error) {
	p, err := e.Platform(project)
	if err != nil {
		return Release{}, err
	}
	env, err := p.environment(name)
	if err != nil {
		return Release{}, err
	}
	if !kubeDeploy(env) {
		return Release{}, errors.New("该环境未配置 K8s 发布目标")
	}
	return e.prepareKubeRelease(project, p, env, kind, source, image)
}
func (e *Engine) ApproveRelease(k string) error {
	r, err := get[Release](e, "release", k)
	if err != nil {
		return err
	}
	return e.approveKubeRelease(r)
}
func (e *Engine) VerifyRelease(k string) (Release, error) {
	return e.verifyKubeRelease(k)
}
