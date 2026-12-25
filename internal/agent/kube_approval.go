package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"devops-agent/internal/credential"
	"devops-agent/internal/deploy"
	"devops-agent/internal/identity"
)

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
	k, err := p.clusterConfig().KubeClientFor(env)
	if err != nil {
		return err
	}
	if r.TargetIdentity == "" || k.Identity != r.TargetIdentity {
		return errors.New("集群、Context 或命名空间已变化，请重新预览")
	}
	manifest := deploy.ManifestOnly(env)
	var plan deploy.ManifestPlan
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
			plan, err = deploy.BuildManifestPlan(r.Project, env, img)
		}
		if err != nil {
			return err
		}
		if plan.Hash != r.ManifestHash {
			return errors.New("清单已变化，请重新预览")
		}
	}

	if manifest {
		statuses := k.WorkloadStatuses(ctx, r.Targets)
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
		w, err := k.Workload(ctx, env)
		if err != nil {
			return err
		}
		if !deploy.SameImage(w.Image, r.PreviousImage) {
			return errors.New("当前版本已变化，请重新预览")
		}
		if deploy.SameImage(w.Image, r.Image) {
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
	r.Started = identity.Now()
	b, _ := json.Marshal(r)
	res, err := e.db.Exec(`UPDATE objects SET data=? WHERE kind='release' AND id=? AND json_extract(data,'$.State')='待授权' AND json_extract(data,'$.Expires')>?`, string(b), r.ID, time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return errors.New("请求已受理或过期")
	}

	if r.Mode == "清单" {
		err = k.ApplyManifestPlanTracked(ctx, env, plan, false, func(i int, state string, cause error) error {
			r.Resources[i].State = state
			if cause != nil {
				r.Resources[i].Problem = credential.Redact(cause.Error())
			}
			return put(e.db, "release", r.ID, r)
		})
	} else {
		err = k.SetImage(ctx, env, r.Image, r.ID)
	}
	if err != nil {
		r.State, r.Problem = "待核对", credential.Redact(err.Error())
		if r.Mode == "清单" {
			r.State = "部分完成"
		}
		_ = put(e.db, "release", r.ID, r)
		return fmt.Errorf("执行结果待核对: %w", err)
	}
	r.State, r.Problem = "执行中", ""
	r.AppliedAt = identity.Now()
	if manifest {
		if latest := k.WorkloadStatuses(ctx, r.Targets); len(latest) > 0 {
			r.Rollout = latest[0]
		}
	} else if latest, readErr := k.Workload(ctx, env); readErr == nil {
		r.Rollout = latest
	}
	return put(e.db, "release", r.ID, r)
}
