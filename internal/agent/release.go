package agent

import (
	"encoding/json"
	"errors"

	"devops-agent/internal/identity"
)

type ResourceApply struct {
	Resource, State, Problem string
}

type Release struct {
	Resources                                                                                                                                             []ResourceApply
	PreviousImages                                                                                                                                        []string
	ManifestSnapshot                                                                                                                                      []manifestFile `json:"-"`
	HasSnapshot                                                                                                                                           bool
	TargetIdentity, ContextNamespace                                                                                                                      string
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

func hashValue(v any) string { b, _ := json.Marshal(v); return identity.Digest(b) }

// ReleaseSummary limits history responses to fields used by cards and approvals.
type ReleaseSummary struct {
	ID, Kind, Environment, State, Expires, Problem, Started, Finished            string
	Mode, Namespace, Workload, Container, Cluster, KubeContext, ContextNamespace string
	Image, Digest, Previous, PreviousImage, ManifestCommit, SourceSHA, SourceRun string
	Resources                                                                    []ResourceApply
	Targets                                                                      []workloadRef
}

func (e *Engine) ReleaseSummaries(project string) ([]ReleaseSummary, error) {
	return projectReleases[ReleaseSummary](e, project)
}
func (e *Engine) Releases(project string) ([]Release, error) {
	return projectReleases[Release](e, project)
}
func projectReleases[T any](e *Engine, project string) ([]T, error) {
	rows, err := e.db.Query("SELECT data FROM objects WHERE kind='release' AND json_extract(data,'$.Project')=? ORDER BY rowid DESC", project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		var data []byte
		var item T
		if err = rows.Scan(&data); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(data, &item); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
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
