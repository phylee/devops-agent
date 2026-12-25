package deploy

import (
	"fmt"
	"strings"
	"time"

	"devops-agent/internal/credential"
	"devops-agent/internal/observe"
	"devops-agent/internal/textutil"
)

func AssessKubeRollout(env observe.Environment, health observe.Observation, target, finished string, at time.Time) (string, string) {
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

func KubeRolloutTimeout(env observe.Environment) time.Duration {
	if env.RolloutTimeoutMinutes > 0 {
		return time.Duration(env.RolloutTimeoutMinutes) * time.Minute
	}
	return 10 * time.Minute
}

func RolloutElapsed(started string, at time.Time) time.Duration {
	t, err := time.Parse(time.RFC3339, started)
	if err != nil {
		return 0
	}
	return at.Sub(t)
}

func TargetPodFailure(w WorkloadStatus, target string) (string, bool) {
	for _, p := range w.Pods {
		if !SameImage(p.Image, target) {
			continue
		}
		switch p.Waiting {
		case "InvalidImageName", "ImagePullBackOff", "ErrImagePull", "CrashLoopBackOff", "CreateContainerConfigError", "CreateContainerError":
			return fmt.Sprintf("Pod %s 处于 %s：%s", p.Name, p.Waiting, textutil.CutText(credential.Redact(p.Message), 300)), true
		}
	}
	return "", false
}

func NonEmpty(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return v
}
