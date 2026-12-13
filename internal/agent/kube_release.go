package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

func kubeDeploy(env Environment) bool {
	return env.Namespace != "" || env.WorkloadKind != "" || env.Workload != "" || env.Container != "" || len(env.Manifests) > 0
}

func manifestOnly(env Environment) bool {
	return len(env.Manifests) > 0 && env.Container == "" && env.Workload == "" && env.WorkloadKind == ""
}

func (e *Engine) prepareKubeRelease(project string, p Platform, env Environment, kind, source, image string) (Release, error) {
	image = strings.TrimSpace(image)
	at := time.Now()
	r := Release{
		ID: id(), Project: project, Kind: kind, Environment: env.Name, Ref: env.Ref, SourceRun: source,
		Expires: at.Add(5 * time.Minute).UTC().Format(time.RFC3339), PolicyHash: p.policyHash(), State: "待授权",
		Backend: "k8s", Mode: "镜像", Namespace: env.Namespace, WorkloadKind: env.WorkloadKind,
		Workload: env.Workload, Container: env.Container, Image: image, Digest: imageDigest(image),
		Manifests: append([]string(nil), env.Manifests...),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	k, err := p.kubeClientFor(env)
	if err != nil {
		return r, err
	}
	r.KubeContext, r.Cluster = k.context, k.cluster
	r.TargetIdentity, r.ContextNamespace = k.identity, k.namespace

	if manifestOnly(env) {
		return e.prepareManifestOnlyRelease(ctx, project, p, env, kind, source, r, k)
	}

	if err := validateTargetImage(image); err != nil {
		return r, err
	}
	w, err := k.workload(ctx, env)
	if err != nil {
		return r, err
	}
	r.Rollout = w
	r.PreviousImage, r.PreviousDigest, r.Previous = w.Image, w.Digest, w.Digest
	if w.Image == "" {
		return r, errors.New("无法读取当前工作负载镜像")
	}
	if sameImage(w.Image, image) {
		return r, errors.New("目标版本已在运行")
	}
	switch kind {
	case "发布":
		if len(env.Manifests) > 0 {
			r.Mode = "清单"
			plan, err := buildManifestPlan(project, env, image)
			if err != nil {
				return r, err
			}
			if err := k.applyManifestPlan(ctx, env, plan, true); err != nil {
				return r, fmt.Errorf("清单预检失败: %w", err)
			}
			r.ManifestCommit, r.ManifestHash = plan.Commit, plan.Hash
			r.ManifestSnapshot = plan.Files
		}
		if strings.TrimSpace(source) != "" {
			ci, err := p.inspectCI(ctx, source)
			if err != nil {
				return r, err
			}
			if ci.Run.Conclusion != "success" {
				return r, errors.New("来源 CI 运行尚未成功完成")
			}
			r.SourceSHA = ci.Run.SHA
		}
		if env.PromoteFrom != "" {
			if err := e.checkKubePromotion(project, env, r); err != nil {
				return r, err
			}
		}
	case "回退":
		target, err := e.kubeRollbackTarget(project, env, image, w.Image, k.identity)
		if err != nil {
			return r, err
		}
		r.Mode, r.SourceSHA, r.SourceRun = target.Mode, target.SourceSHA, target.SourceRun
		if target.Mode == "清单" {
			if len(target.Manifests) == 0 || (target.ManifestCommit == "" && len(target.ManifestSnapshot) == 0) {
				return r, errors.New("回退目标缺少清单快照")
			}
			r.Manifests = append([]string(nil), target.Manifests...)
			r.ManifestCommit = target.ManifestCommit
			r.ManifestSnapshot = target.ManifestSnapshot
			plan, err := releaseManifestPlan(project, Release{Manifests: target.Manifests, ManifestCommit: target.ManifestCommit, ManifestSnapshot: target.ManifestSnapshot}, env, image)
			if err != nil {
				return r, err
			}
			if plan.Hash != target.ManifestHash {
				return r, errors.New("回退清单与发布记录不一致")
			}
			if err := k.applyManifestPlan(ctx, env, plan, true); err != nil {
				return r, fmt.Errorf("回退预检失败: %w", err)
			}
			r.ManifestHash = plan.Hash
		}
	default:
		return r, errors.New("操作类型无效")
	}
	r.PlanHash = kubePlanHash(p, env, r)
	return r, e.storePreview(r)
}

// prepareManifestOnlyRelease 处理“只给一个 YAML、按原样 apply”的环境。
func (e *Engine) prepareManifestOnlyRelease(ctx context.Context, project string, p Platform, env Environment, kind, source string, r Release, k *kubeClient) (Release, error) {
	r.Mode = "清单"
	switch kind {
	case "发布":
		if r.Image != "" {
			if err := validateTargetImage(r.Image); err != nil {
				return r, err
			}
		}
		r.ImageOverride = r.Image
		plan, err := buildManifestPlan(project, env, r.ImageOverride)
		if err != nil {
			return r, err
		}
		if err := k.applyManifestPlan(ctx, env, plan, true); err != nil {
			return r, fmt.Errorf("清单预检失败: %w", err)
		}
		r.ManifestCommit, r.ManifestHash = plan.Commit, plan.Hash
		r.ManifestSnapshot = plan.Files
		r.Targets, r.TargetImages = append([]workloadRef(nil), plan.Workloads...), append([]string(nil), plan.Images...)
		if len(r.TargetImages) == 0 || r.TargetImages[0] == "" {
			return r, errors.New("清单中没有可读取镜像的工作负载")
		}
		r.Image, r.Digest = r.TargetImages[0], imageDigest(r.TargetImages[0])
		if strings.TrimSpace(source) != "" {
			ci, err := p.inspectCI(ctx, source)
			if err != nil {
				return r, err
			}
			if ci.Run.Conclusion != "success" {
				return r, errors.New("来源 CI 运行尚未成功完成")
			}
			r.SourceSHA = ci.Run.SHA
		}
	case "回退":
		_, target, err := e.manifestRollbackPair(project, env, k.identity)
		if err != nil {
			return r, err
		}
		if len(target.Manifests) == 0 || (target.ManifestCommit == "" && len(target.ManifestSnapshot) == 0) {
			return r, errors.New("回退目标缺少清单快照")
		}
		if r.Image != "" && !sameImage(r.Image, target.Image) {
			return r, errors.New("回退目标必须是上一个已验证发布的镜像；可留空自动选择")
		}
		plan, err := releaseManifestPlan(project, *target, env, target.ImageOverride)
		if err != nil {
			return r, err
		}
		if plan.Hash != target.ManifestHash {
			return r, errors.New("回退清单与发布记录不一致")
		}
		if err := k.applyManifestPlan(ctx, env, plan, true); err != nil {
			return r, fmt.Errorf("回退预检失败: %w", err)
		}
		r.Manifests = append([]string(nil), target.Manifests...)
		r.ManifestCommit, r.ManifestHash = target.ManifestCommit, plan.Hash
		r.ManifestSnapshot = target.ManifestSnapshot
		r.ImageOverride = target.ImageOverride
		r.SourceSHA, r.SourceRun = target.SourceSHA, target.SourceRun
		r.Targets, r.TargetImages = append([]workloadRef(nil), plan.Workloads...), append([]string(nil), plan.Images...)
		if len(r.TargetImages) == 0 || r.TargetImages[0] == "" {
			return r, errors.New("回退目标没有可读取镜像的工作负载")
		}
		r.Image, r.Digest = r.TargetImages[0], imageDigest(r.TargetImages[0])
	default:
		return r, errors.New("操作类型无效")
	}
	statuses := k.workloadStatuses(ctx, r.Targets)
	if len(statuses) == 0 {
		return r, errors.New("无法读取清单工作负载的当前状态")
	}
	for _, st := range statuses {
		if st.Failed {
			return r, errors.New(st.Message)
		}
		r.PreviousImages = append(r.PreviousImages, st.Image)
	}
	r.PreviousImage, r.PreviousDigest, r.Previous = statuses[0].Image, statuses[0].Digest, statuses[0].Digest
	r.Rollout = statuses[0]

	if env.PromoteFrom != "" {
		if err := e.checkKubePromotion(project, env, r); err != nil {
			return r, err
		}
	}
	r.PlanHash = kubePlanHash(p, env, r)
	return r, e.storePreview(r)
}

// manifestRollbackPair 返回“当前”和“上一个已验证发布”，用于按 YAML 原样回退。
func (e *Engine) manifestRollbackPair(project string, env Environment, identity string) (*Release, *Release, error) {
	history, err := e.Releases(project)
	if err != nil {
		return nil, nil, err
	}
	var cur, target *Release
	for i := range history {
		v := &history[i]
		if v.TargetIdentity != identity || v.Backend != "k8s" || v.Environment != env.Name || v.State != "已验证" {
			continue
		}
		if cur == nil {
			cur = v
		} else if target == nil {
			target = v
			break
		}
	}
	if cur == nil {
		return nil, nil, errors.New("当前版本没有已验证的发布记录")
	}
	if target == nil {
		return nil, nil, errors.New("没有可回退的历史版本")
	}
	if err := e.loadSnapshot(target); err != nil {
		return nil, nil, err
	}
	return cur, target, nil
}

func kubePlanHash(p Platform, env Environment, r Release) string {
	return hashValue(map[string]any{
		"target": r.TargetIdentity, "policy": r.PolicyHash, "env": env, "kind": r.Kind, "image": r.Image,
		"previous": r.PreviousImage, "previousImages": r.PreviousImages, "manifest": r.ManifestHash, "override": r.ImageOverride,
	})
}

func (e *Engine) checkKubePromotion(project string, env Environment, r Release) error {
	history, err := e.Releases(project)
	if err != nil {
		return err
	}
	for _, v := range history {
		if v.Environment != env.PromoteFrom || v.State != "已验证" || v.Digest != r.Digest {
			continue
		}
		if r.SourceSHA == "" || v.SourceSHA == "" || v.SourceSHA == r.SourceSHA {
			return nil
		}
	}
	return errors.New("同一制品尚未通过上游环境验证")
}

type kubeRollback struct {
	ManifestSnapshot                                         []manifestFile
	Mode, ManifestCommit, ManifestHash, SourceSHA, SourceRun string
	Manifests                                                []string
}

// kubeRollbackTarget 找到“引入当前版本”的发布，并确认目标镜像正是它的上一版本。
// 清单回退还要找到目标版本的清单快照；没有快照时只能回退到已记录的镜像版本。
func (e *Engine) kubeRollbackTarget(project string, env Environment, image, current, identity string) (kubeRollback, error) {
	history, err := e.Releases(project)
	if err != nil {
		return kubeRollback{}, err
	}
	var cur *Release
	for i := range history {
		v := &history[i]
		if v.TargetIdentity == identity && v.Backend == "k8s" && v.Environment == env.Name && v.State == "已验证" && sameImage(v.Image, current) {
			cur = v
			break
		}
	}
	if cur == nil {
		return kubeRollback{}, errors.New("当前版本没有对应的已验证发布记录")
	}
	if !sameImage(cur.PreviousImage, image) {
		return kubeRollback{}, errors.New("回退目标必须是当前版本的上一版本")
	}
	if cur.Mode == "清单" {
		var target *Release
		for i := range history {
			v := &history[i]
			if v.TargetIdentity == identity && v.Backend == "k8s" && v.Environment == env.Name && v.State == "已验证" && v.Mode == "清单" && sameImage(v.Image, image) && len(v.Manifests) > 0 && (v.ManifestCommit != "" || v.HasSnapshot) {
				target = v
				break
			}
		}
		if target == nil {
			return kubeRollback{}, errors.New("回退目标没有可复用的清单快照")
		}
		if err := e.loadSnapshot(target); err != nil {
			return kubeRollback{}, err
		}
		return kubeRollback{ManifestSnapshot: target.ManifestSnapshot, Mode: "清单", Manifests: append([]string(nil), target.Manifests...), ManifestCommit: target.ManifestCommit, ManifestHash: target.ManifestHash, SourceSHA: target.SourceSHA, SourceRun: target.SourceRun}, nil
	}
	return kubeRollback{Mode: "镜像"}, nil
}

func (e *Engine) approveKubeRelease(probe Release) error {
	r := probe
	p, err := e.Platform(r.Project)
	if err != nil {
		return err
	}
	deadline, err := time.Parse(time.RFC3339, r.Expires)
	if err != nil || !time.Now().Before(deadline) || r.State != "待授权" || p.policyHash() != r.PolicyHash {
		return errors.New("审批已失效，请重新预览")
	}
	env, err := p.environment(r.Environment)
	if err != nil {
		return err
	}
	if kubePlanHash(p, env, r) != r.PlanHash {
		return errors.New("发布计划已变化，请重新预览")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	k, err := p.kubeClientFor(env)
	if err != nil {
		return err
	}
	if r.TargetIdentity == "" || k.identity != r.TargetIdentity {
		return errors.New("集群、Context 或命名空间已变化，请重新预览")
	}
	manifest := manifestOnly(env)
	var plan manifestPlan
	if r.Mode == "清单" {
		img := r.Image
		if manifest {
			img = r.ImageOverride
		}
		if r.Kind == "回退" {
			if err = e.loadSnapshot(&r); err != nil {
				return err
			}
			plan, err = releaseManifestPlan(r.Project, r, env, img)
		} else {
			plan, err = buildManifestPlan(r.Project, env, img)
		}
		if err != nil {
			return err
		}
		if plan.Hash != r.ManifestHash {
			return errors.New("清单已变化，请重新预览")
		}
	}

	if manifest {
		statuses := k.workloadStatuses(ctx, r.Targets)
		if len(statuses) == 0 {
			return errors.New("无法读取清单工作负载的当前状态")
		}
		for i, st := range statuses {
			if st.Failed {
				return errors.New(st.Message)
			}
			previous := r.PreviousImage
			if len(r.PreviousImages) > i {
				previous = r.PreviousImages[i]
			}
			if st.Image != previous {
				return errors.New("当前版本已变化，请重新预览")
			}
		}

	} else {
		w, err := k.workload(ctx, env)
		if err != nil {
			return err
		}
		if !sameImage(w.Image, r.PreviousImage) {
			return errors.New("当前版本已变化，请重新预览")
		}
		if sameImage(w.Image, r.Image) {
			return errors.New("目标版本已在运行")
		}
	}

	if r.Mode == "清单" {
		r.Resources = make([]ResourceApply, len(plan.Documents))
		for i, d := range plan.Documents {
			r.Resources[i] = ResourceApply{Resource: d.Object.GetKind() + "/" + d.Object.GetNamespace() + "/" + d.Object.GetName(), State: "待执行"}
		}
	}
	r.State = "待核对"
	r.Started = now()
	b, _ := json.Marshal(r)
	res, err := e.db.Exec(`UPDATE objects SET data=? WHERE kind='release' AND id=? AND json_extract(data,'$.State')='待授权' AND json_extract(data,'$.Expires')>?`, string(b), r.ID, time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return errors.New("请求已受理或过期")
	}

	if r.Mode == "清单" {
		err = k.applyManifestPlanTracked(ctx, env, plan, false, func(i int, state string, cause error) error {
			r.Resources[i].State = state
			if cause != nil {
				r.Resources[i].Problem = redact(cause.Error())
			}
			return put(e.db, "release", r.ID, r)
		})
	} else {
		err = k.setImage(ctx, env, r.Image, r.ID)
	}
	if err != nil {
		r.State, r.Problem = "待核对", redact(err.Error())
		if r.Mode == "清单" {
			r.State = "部分完成"
		}
		_ = put(e.db, "release", r.ID, r)
		return fmt.Errorf("执行结果待核对: %w", err)
	}
	r.State, r.Problem = "执行中", ""
	r.AppliedAt = now()
	if manifest {
		if latest := k.workloadStatuses(ctx, r.Targets); len(latest) > 0 {
			r.Rollout = latest[0]
		}
	} else if latest, readErr := k.workload(ctx, env); readErr == nil {
		r.Rollout = latest
	}
	return put(e.db, "release", r.ID, r)
}

func (e *Engine) verifyKubeRelease(k string) (Release, error) {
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
	if err != nil {
		return r, err
	}
	if p.policyHash() != r.PolicyHash {
		r.State, r.Problem = "待人工确认", "发布绑定已变化，需要重新预览"
		return r, put(e.db, "release", k, r)
	}
	env, err := p.environment(r.Environment)
	if err != nil {
		return r, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	kc, err := p.kubeClientFor(env)
	if err != nil {
		return r, err
	}
	if r.TargetIdentity == "" || kc.identity != r.TargetIdentity {
		r.State, r.Problem = "待人工确认", "集群、Context 或命名空间与预览不一致，请核对部署目标"
		return r, put(e.db, "release", k, r)
	}
	if r.Mode == "清单" {
		if len(r.Resources) == 0 {
			r.State, r.Problem = "待人工确认", "缺少逐资源执行记录，请重新预览发布"
			return r, put(e.db, "release", k, r)
		}
		for _, resource := range r.Resources {
			if resource.State != "已应用" {
				r.State, r.Problem = "部分完成", "资源未确认应用完成："+resource.Resource+"（"+resource.State+"），请重新预览发布"
				return r, put(e.db, "release", k, r)
			}
		}
		image := r.Image
		if manifestOnly(env) {
			image = r.ImageOverride
		}
		if err = e.loadSnapshot(&r); err != nil {
			return r, err
		}
		plan, planErr := releaseManifestPlan(r.Project, r, env, image)
		if planErr == nil && len(plan.Documents) != len(r.Resources) {
			planErr = errors.New("资源执行记录与清单不一致")
		}
		if planErr == nil {
			planErr = kc.verifyManifestResources(ctx, env, plan)
		}
		if planErr != nil {
			r.State, r.Problem = "待人工确认", redact(planErr.Error())
			return r, put(e.db, "release", k, r)
		}
	}
	nowAt := time.Now()
	manifest := manifestOnly(env)

	if manifest {
		statuses := kc.workloadStatuses(ctx, r.Targets)
		if len(statuses) == 0 {
			r.Problem = "无法读取清单工作负载的当前状态"
			return r, errors.New(r.Problem)
		}
		r.Rollout = statuses[0]
		applied := true
		for i := range statuses {
			if len(r.TargetImages) > i && !sameImage(statuses[i].Image, r.TargetImages[i]) {
				applied = false
			}
			if !statuses[i].Complete {
				applied = false
			}
			if statuses[i].Failed {
				r.State, r.Problem = "失败", nonEmpty(statuses[i].Message, "工作负载报告失败")
				return r, put(e.db, "release", k, r)
			}
			if msg, failed := targetPodFailure(statuses[i], r.Image); failed {
				r.State, r.Problem = "失败", msg
				return r, put(e.db, "release", k, r)
			}
		}
		if !applied {
			if r.AppliedAt != "" && rolloutElapsed(r.Started, nowAt) > kubeRolloutTimeout(env) {
				r.State, r.Problem = "待人工确认", "部署超时，工作负载仍未更新到目标版本"
			} else if r.State == "待核对" && r.AppliedAt == "" {
				r.State = "待核对"
			} else {
				r.State = "执行中"
			}
			return r, put(e.db, "release", k, r)
		}
		if r.Finished == "" {
			r.Finished = nowAt.UTC().Format(time.RFC3339)
		}
		r.Health = e.kubeObservation(ctx, r.Project, p, env, nowAt)
		r.State, r.Problem = assessKubeRollout(env, r.Health, r.Digest, r.Finished, nowAt)
		return r, put(e.db, "release", k, r)
	}

	w, err := kc.workload(ctx, env)
	if err != nil {
		r.Problem = redact(err.Error())
		return r, err
	}
	r.Rollout = w

	if !sameImage(w.Image, r.Image) {
		if w.Failed {
			r.State, r.Problem = "失败", nonEmpty(w.Message, "工作负载报告失败")
		} else if r.AppliedAt != "" && rolloutElapsed(r.Started, nowAt) > kubeRolloutTimeout(env) {
			r.State, r.Problem = "待人工确认", "部署超时，工作负载仍未更新到目标镜像"
		} else if r.State == "待核对" && r.AppliedAt == "" {
			r.State = "待核对"
		} else {
			r.State = "执行中"
		}
		return r, put(e.db, "release", k, r)
	}

	if !w.Complete {
		if msg, failed := targetPodFailure(w, r.Image); failed {
			r.State, r.Problem = "失败", msg
		} else if w.Failed {
			r.State, r.Problem = "失败", nonEmpty(w.Message, "工作负载报告失败")
		} else if rolloutElapsed(r.Started, nowAt) > kubeRolloutTimeout(env) {
			r.State, r.Problem = "待人工确认", "rollout 超时，副本未全部就绪"
		} else {
			r.State = "执行中"
		}
		return r, put(e.db, "release", k, r)
	}

	if msg, failed := targetPodFailure(w, r.Image); failed {
		r.State, r.Problem = "失败", msg
		return r, put(e.db, "release", k, r)
	}
	if w.Digest != "" && w.Digest != r.Digest {
		r.State, r.Problem = "待人工确认", "工作负载实际拉取的镜像摘要与目标不符"
		return r, put(e.db, "release", k, r)
	}
	if r.Finished == "" {
		r.Finished = nowAt.UTC().Format(time.RFC3339)
	}
	r.Health = e.kubeObservation(ctx, r.Project, p, env, nowAt)
	r.State, r.Problem = assessKubeRollout(env, r.Health, r.Digest, r.Finished, nowAt)
	return r, put(e.db, "release", k, r)
}

func assessKubeRollout(env Environment, health Observation, target, finished string, at time.Time) (string, string) {
	if !health.Configured {
		if len(health.Issues) > 0 {
			return "待人工确认", strings.Join(health.Issues, "；")
		}
		return "已验证", "已确认工作负载 rollout；未配置健康指标"
	}
	t, err := time.Parse(time.RFC3339, finished)
	if err != nil || at.Before(t) {
		return "待人工确认", "rollout 完成时间缺失或与本机时钟不一致"
	}
	elapsed := at.Sub(t)
	window := time.Duration(env.WindowMinutes) * time.Minute
	if elapsed < window {
		return "观察中", ""
	}
	if health.Healthy && (health.Digest == "" || health.Digest == target) {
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
	case health.Digest != "" && health.Digest != target:
		reason = "指标报告的运行版本与目标摘要不符"
	case health.Requests < env.MinRequests:
		reason = fmt.Sprintf("窗口请求数 %.0f，最低要求 %.0f", health.Requests, env.MinRequests)
	}
	return "待人工确认", "观察超时：" + reason
}

func kubeRolloutTimeout(env Environment) time.Duration {
	if env.RolloutTimeoutMinutes > 0 {
		return time.Duration(env.RolloutTimeoutMinutes) * time.Minute
	}
	return 10 * time.Minute
}

func rolloutElapsed(started string, at time.Time) time.Duration {
	t, err := time.Parse(time.RFC3339, started)
	if err != nil {
		return 0
	}
	return at.Sub(t)
}

func targetPodFailure(w WorkloadStatus, target string) (string, bool) {
	for _, p := range w.Pods {
		if !sameImage(p.Image, target) {
			continue
		}
		switch p.Waiting {
		case "InvalidImageName", "ImagePullBackOff", "ErrImagePull", "CrashLoopBackOff", "CreateContainerConfigError", "CreateContainerError":
			return fmt.Sprintf("Pod %s 处于 %s：%s", p.Name, p.Waiting, cutText(redact(p.Message), 300)), true
		}
	}
	return "", false
}

func nonEmpty(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return v
}

// kubeObservation 优先使用新的观测检查项；未配置检查项时退回旧的 Prometheus/Loki 查询。
// 发布核对只取指标、版本和日志证据，不写入 incident 记录。
func (e *Engine) kubeObservation(ctx context.Context, project string, p Platform, env Environment, at time.Time) Observation {
	checks := effectiveChecks(p, env)
	if len(checks) == 0 {
		return p.observe(ctx, env, at, false)
	}
	conns := map[string]Connection{}
	for _, c := range effectiveConnections(p) {
		conns[c.ID] = c
	}
	window := time.Duration(env.WindowMinutes) * time.Minute
	evs := make([]Evidence, 0, len(checks))
	for _, check := range checks {
		if check.Kind == "change" {
			continue
		}
		conn, ok := conns[check.Connection]
		if !ok {
			evs = append(evs, Evidence{ID: check.ID, Check: check.ID, Title: check.Title, Kind: check.Kind, Source: check.Connection, Status: "error", Issues: []string{"连接未登记: " + check.Connection}})
			continue
		}
		evs = append(evs, runEvidence(ctx, conn, env, check, check.ID, at.Add(-window), at))
	}
	findings, degraded, missing, _ := buildFindings(env, checks, evs, nil)
	o := Observation{
		At: at.UTC().Format(time.RFC3339), Service: env.Service, Environment: env.Name,
		Minutes: env.WindowMinutes, Configured: true, Healthy: !degraded && !missing,
	}
	for _, ev := range evs {
		if ev.Status != "ok" {
			continue
		}
		if ev.Kind == "version" {
			o.Digest = ev.Value
			continue
		}
		if ev.Kind != "metric" {
			continue
		}
		v, err := strconv.ParseFloat(ev.Value, 64)
		if err != nil {
			continue
		}
		switch ev.Check {
		case "requests":
			o.Requests = v
		case "error_rate":
			o.ErrorRate = v
		case "latency":
			o.Latency = v
		case "success":
			o.Success = v
		}
	}
	for _, f := range findings {
		if f.Status == "breach" || f.Status == "unknown" {
			o.Issues = append(o.Issues, f.Title+"："+f.Reason)
		}
	}
	return o
}

func releaseManifestPlan(project string, r Release, env Environment, image string) (manifestPlan, error) {
	if len(r.ManifestSnapshot) > 0 {
		return parseManifestFiles(r.ManifestSnapshot, env, image)
	}
	return buildManifestPlanAt(project, r.Manifests, r.ManifestCommit, env, image)
}
