package agent

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"devops-agent/internal/identity"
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
		ID: identity.NewID(), Project: project, Kind: kind, Environment: env.Name, Ref: env.Ref, SourceRun: source,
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
