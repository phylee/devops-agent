package agent

import (
	"context"
	"errors"
	"time"

	"devops-agent/internal/credential"
	"devops-agent/internal/deploy"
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
	kc, err := p.clusterConfig().KubeClientFor(env)
	if err != nil {
		return r, err
	}
	if r.TargetIdentity == "" || kc.Identity != r.TargetIdentity {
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
		if deploy.ManifestOnly(env) {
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
			planErr = kc.VerifyManifestResources(ctx, env, plan)
		}
		if planErr != nil {
			r.State, r.Problem = "待人工确认", credential.Redact(planErr.Error())
			return r, put(e.db, "release", k, r)
		}
	}
	nowAt := time.Now()
	manifest := deploy.ManifestOnly(env)

	if manifest {
		statuses := kc.WorkloadStatuses(ctx, r.Targets)
		if len(statuses) == 0 {
			r.Problem = "无法读取清单工作负载的当前状态"
			return r, errors.New(r.Problem)
		}
		r.Rollout = statuses[0]
		applied := true
		for i := range statuses {
			if len(r.TargetImages) > i && !deploy.SameImage(statuses[i].Image, r.TargetImages[i]) {
				applied = false
			}
			if !statuses[i].Complete {
				applied = false
			}
			if statuses[i].Failed {
				r.State, r.Problem = "失败", deploy.NonEmpty(statuses[i].Message, "工作负载报告失败")
				return r, put(e.db, "release", k, r)
			}
			if msg, failed := deploy.TargetPodFailure(statuses[i], r.Image); failed {
				r.State, r.Problem = "失败", msg
				return r, put(e.db, "release", k, r)
			}
		}
		if !applied {
			if r.AppliedAt != "" && deploy.RolloutElapsed(r.Started, nowAt) > deploy.KubeRolloutTimeout(env) {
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
		r.State, r.Problem = deploy.AssessKubeRollout(env, r.Health, r.Digest, r.Finished, nowAt)
		return r, put(e.db, "release", k, r)
	}

	w, err := kc.Workload(ctx, env)
	if err != nil {
		r.Problem = credential.Redact(err.Error())
		return r, err
	}
	r.Rollout = w

	if !deploy.SameImage(w.Image, r.Image) {
		if w.Failed {
			r.State, r.Problem = "失败", deploy.NonEmpty(w.Message, "工作负载报告失败")
		} else if r.AppliedAt != "" && deploy.RolloutElapsed(r.Started, nowAt) > deploy.KubeRolloutTimeout(env) {
			r.State, r.Problem = "待人工确认", "部署超时，工作负载仍未更新到目标镜像"
		} else if r.State == "待核对" && r.AppliedAt == "" {
			r.State = "待核对"
		} else {
			r.State = "执行中"
		}
		return r, put(e.db, "release", k, r)
	}

	if !w.Complete {
		if msg, failed := deploy.TargetPodFailure(w, r.Image); failed {
			r.State, r.Problem = "失败", msg
		} else if w.Failed {
			r.State, r.Problem = "失败", deploy.NonEmpty(w.Message, "工作负载报告失败")
		} else if deploy.RolloutElapsed(r.Started, nowAt) > deploy.KubeRolloutTimeout(env) {
			r.State, r.Problem = "待人工确认", "rollout 超时，副本未全部就绪"
		} else {
			r.State = "执行中"
		}
		return r, put(e.db, "release", k, r)
	}

	if msg, failed := deploy.TargetPodFailure(w, r.Image); failed {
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
	r.State, r.Problem = deploy.AssessKubeRollout(env, r.Health, r.Digest, r.Finished, nowAt)
	return r, put(e.db, "release", k, r)
}
