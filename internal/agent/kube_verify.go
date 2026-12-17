package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"devops-agent/internal/credential"
	"devops-agent/internal/textutil"
)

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
			r.State, r.Problem = "待人工确认", credential.Redact(planErr.Error())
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
		r.Problem = credential.Redact(err.Error())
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
			return fmt.Sprintf("Pod %s 处于 %s：%s", p.Name, p.Waiting, textutil.CutText(credential.Redact(p.Message), 300)), true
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
