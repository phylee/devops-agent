package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

type Release struct {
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
func (p Platform) checkSource(ctx context.Context, r Release) error {
	env, err := p.environment(r.Environment)
	if err != nil {
		return err
	}
	ci, err := p.inspectCI(ctx, r.SourceRun)
	if err != nil {
		return err
	}
	if p.ciProvider() == "jenkins" {
		if ci.Run.SHA == "" {
			return errors.New("Jenkins 构建未记录提交 SHA，无法校验制品来源")
		}
		if !ci.Current || ci.Run.Conclusion != "success" || ci.Run.Path != p.CI.buildJobPath(env) || (ci.Run.Branch != "" && ci.Run.Branch != env.Ref) || ci.Run.SHA != r.SourceSHA {
			return errors.New("制品来源未通过校验，请检查 CI、分支及最新提交")
		}
	} else if !ci.Current || ci.Run.Conclusion != "success" || ci.Run.Branch != env.Ref || ci.Run.SHA != r.SourceSHA || ci.Run.Path != ".github/workflows/"+env.BuildWorkflow {
		return errors.New("制品来源未通过校验，请检查 CI、分支及最新提交")
	}
	expected := "image-" + strings.Replace(r.Digest, ":", "-", 1)
	for _, a := range ci.Artifacts {
		if !a.Expired && (a.Name == expected || a.Name == expected+".txt") {
			return nil
		}
	}
	return errors.New("CI 未发布与镜像摘要相符的制品记录")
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
	if !hasDeploy(env) {
		return Release{}, errors.New("该环境未配置发布目标，只能在运维页排查")
	}
	if kubeDeploy(env) {
		return e.prepareKubeRelease(project, p, env, kind, source, image)
	}
	// 旧绑定兼容：环境未配置 K8s 工作负载时，仍由 CI 工作流派发部署。
	ctx, c := context.WithTimeout(context.Background(), time.Minute)
	defer c()
	at := time.Now()
	r := Release{ID: id(), Project: project, Kind: kind, Environment: name, Workflow: env.Workflow, Ref: env.Ref, Digest: image, SourceRun: source, Expires: at.Add(5 * time.Minute).UTC().Format(time.RFC3339), PolicyHash: hashValue(p), State: "待授权"}
	if !shaDigest.MatchString(image) {
		return r, errors.New("需要不可变 sha256 镜像摘要")
	}
	h := p.observe(ctx, env, at, false)
	if h.Digest == "" || h.Digest == image {
		return r, errors.New("当前版本未知或已是目标版本")
	}
	r.Previous = h.Digest
	switch kind {
	case "发布":
		ci, err := p.inspectCI(ctx, source)
		if err != nil {
			return r, err
		}
		r.SourceSHA = ci.Run.SHA
		if err = p.checkSource(ctx, r); err != nil {
			return r, err
		}
		if env.PromoteFrom != "" {
			history, err := e.Releases(project)
			if err != nil {
				return r, err
			}
			found := false
			for _, v := range history {
				if v.State == "已验证" && v.Environment == env.PromoteFrom && v.Digest == image && v.SourceSHA == r.SourceSHA {
					found = true
					break
				}
			}
			if !found {
				return r, errors.New("同一制品尚未通过上游环境验证")
			}
		}
	case "回退":
		history, err := e.Releases(project)
		if err != nil {
			return r, err
		}
		found := false
		for _, v := range history {
			if v.Environment == name && v.Digest == r.Previous && v.Previous == image && v.RemoteID != 0 {
				found = true
				break
			}
		}
		if !found {
			return r, errors.New("回退目标必须匹配已记录部署的先前版本")
		}
	default:
		return r, errors.New("操作类型无效")
	}
	return r, put(e.db, "release", r.ID, r)
}
func (e *Engine) ApproveRelease(k string) error {
	r, err := get[Release](e, "release", k)
	if err != nil {
		return err
	}
	if r.Backend == "k8s" {
		return e.approveKubeRelease(r)
	}
	// 旧绑定兼容：审批后调用 CI 发布工作流；新配置应使用 K8s 字段。
	p, err := e.Platform(r.Project)
	if err != nil {
		return err
	}
	deadline, err := time.Parse(time.RFC3339, r.Expires)
	if err != nil || !time.Now().Before(deadline) || r.State != "待授权" || hashValue(p) != r.PolicyHash {
		return errors.New("审批已失效，请重新预览")
	}
	env, err := p.environment(r.Environment)
	if err != nil {
		return err
	}
	ctx, c := context.WithTimeout(context.Background(), time.Minute)
	defer c()
	if r.Kind == "发布" {
		if err := p.checkSource(ctx, r); err != nil {
			return err
		}
	}
	h := p.observe(ctx, env, time.Now(), false)
	if h.Digest != r.Previous {
		return errors.New("当前版本已变化，请重新预览")
	}
	r.State = "待核对"
	r.Started = now()
	b, _ := json.Marshal(r)
	res, err := e.db.Exec(`UPDATE objects SET data=? WHERE kind='release' AND id=? AND json_extract(data,'$.State')='待授权' AND json_extract(data,'$.Expires')>?`, string(b), k, time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return errors.New("请求已受理或过期")
	}
	var queue string
	if p.ciProvider() == "jenkins" {
		queue, err = p.dispatchJenkins(ctx, r, env)
	} else {
		err = p.github(ctx, "POST", "/actions/workflows/"+url.PathEscape(r.Workflow)+"/dispatches", map[string]any{"ref": r.Ref, "inputs": map[string]string{"operation_id": r.ID, "environment": r.Environment, "expected_digest": r.Previous, "target_digest": r.Digest, "operation": r.Kind}}, nil)
	}
	if err != nil {
		return fmt.Errorf("请求结果待核对: %w", err)
	}
	if queue != "" {
		r.Queue = queue
		return put(e.db, "release", r.ID, r)
	}
	return nil
}
func (e *Engine) VerifyRelease(k string) (Release, error) {
	if probe, err := get[Release](e, "release", k); err == nil && probe.Backend == "k8s" {
		return e.verifyKubeRelease(k)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	r, err := get[Release](e, "release", k)
	if err != nil {
		return r, err
	}
	if r.State == "待授权" || r.State == "已验证" {
		return r, nil
	}
	p, err := e.Platform(r.Project)
	if err != nil || hashValue(p) != r.PolicyHash {
		return r, errors.New("发布绑定已变化，需要人工核对")
	}
	env, err := p.environment(r.Environment)
	if err != nil {
		return r, err
	}
	ctx, c := context.WithTimeout(context.Background(), time.Minute)
	defer c()
	var run Run
	if p.ciProvider() == "jenkins" {
		run, err = p.verifyJenkinsRun(ctx, r, env)
		if err != nil {
			if errors.Is(err, errNoMatch) {
				return r, errors.New("尚未找到对应运行，保留待核对状态")
			}
			return r, err
		}
		if run.ID == 0 {
			if run.URL == "" {
				return r, errors.New("尚未找到对应运行，保留待核对状态")
			}
			r.Queue = run.URL
			r.RunURL = run.URL
			r.State = "执行中"
			return r, put(e.db, "release", k, r)
		}
	} else {
		if r.RemoteID != 0 {
			err = p.github(ctx, "GET", fmt.Sprintf("/actions/runs/%d", r.RemoteID), nil, &run)
		} else {
			var runs struct {
				Runs []Run `json:"workflow_runs"`
			}
			err = p.github(ctx, "GET", "/actions/workflows/"+url.PathEscape(r.Workflow)+"/runs?event=workflow_dispatch&per_page=100&branch="+url.QueryEscape(r.Ref), nil, &runs)
			for _, v := range runs.Runs {
				if v.Title == "devops-agent "+r.ID {
					if run.ID != 0 {
						return r, errors.New("多个远端运行匹配，需人工核对")
					}
					run = v
				}
			}
		}
		if err != nil {
			return r, err
		}
		if run.ID == 0 {
			return r, errors.New("尚未找到对应运行，保留待核对状态")
		}
	}
	r.RemoteID = run.ID
	r.RunURL = run.URL
	r.State = "执行中"
	if run.Status == "completed" {
		if run.Conclusion != "success" {
			r.State = "失败"
			r.Problem = run.Conclusion
		} else {
			at := time.Now()
			r.Health = p.observe(ctx, env, at, false)
			r.State, r.Problem = assessRollout(env, r.Health, r.Digest, run.UpdatedAt, at)
		}
	}
	return r, put(e.db, "release", k, r)
}

func assessRollout(env Environment, health Observation, target, updated string, at time.Time) (string, string) {
	finished, err := time.Parse(time.RFC3339, updated)
	if err != nil || at.Before(finished) {
		return "待人工确认", "远端完成时间缺失或与本机时钟不一致"
	}
	elapsed := at.Sub(finished)
	window := time.Duration(env.WindowMinutes) * time.Minute
	if elapsed < window {
		return "观察中", ""
	}
	if health.Healthy && health.Digest == target {
		return "已验证", ""
	}
	timeout := time.Duration(env.ObservationTimeoutMinutes) * time.Minute
	if timeout == 0 {
		timeout = 3 * window
	}
	if elapsed < timeout {
		return "观察中", ""
	}
	reason := "健康指标未达到环境阈值"
	switch {
	case len(health.Issues) > 0:
		reason = strings.Join(health.Issues, "；")
	case health.Digest != target:
		reason = "实际运行版本与目标摘要不符"
	case health.Requests < env.MinRequests:
		reason = fmt.Sprintf("窗口请求数 %.0f，最低要求 %.0f", health.Requests, env.MinRequests)
	}
	return "待人工确认", "观察超时：" + reason
}
