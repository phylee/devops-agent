package agent

import (
	"fmt"
	"strings"

	"devops-agent/internal/identity"
	"devops-agent/internal/observe"
)

func effectiveConnections(p Platform) []Connection {
	out := append([]Connection(nil), p.Connections...)
	has := func(kind, raw string) bool {
		for _, c := range out {
			if c.Kind == kind && strings.TrimRight(c.URL, "/") == strings.TrimRight(raw, "/") {
				return true
			}
		}
		return false
	}
	if p.Prometheus != "" && !has("prometheus", p.Prometheus) {
		out = append(out, Connection{ID: "legacy-prometheus", Name: "Prometheus", Kind: "prometheus", URL: p.Prometheus, Token: p.TelemetryToken})
	}
	if p.Loki != "" && !has("loki", p.Loki) {
		out = append(out, Connection{ID: "legacy-loki", Name: "Loki", Kind: "loki", URL: p.Loki, Token: p.TelemetryToken})
	}
	return out
}

func effectiveChecks(p Platform, env Environment) []Check {
	if len(env.Checks) > 0 {
		out := make([]Check, len(env.Checks))
		copy(out, env.Checks)
		for i := range out {
			_ = observe.NormalizeCheck(&out[i])
		}
		return out
	}
	out := []Check{}
	if env.CurrentDigestQuery != "" {
		out = append(out, Check{ID: "version", Title: "运行版本", Kind: "version", Connection: "legacy-prometheus", Query: env.CurrentDigestQuery, Severity: "critical", Compare: "baseline"})
	}
	if env.RequestCountQuery != "" {
		out = append(out, Check{ID: "requests", Title: "请求数", Kind: "metric", Connection: "legacy-prometheus", Query: env.RequestCountQuery, Min: observe.FloatPtr(env.MinRequests), Unit: "次", Severity: "warn", Compare: "baseline"})
	}
	if env.ErrorRateQuery != "" {
		out = append(out, Check{ID: "error_rate", Title: "错误率", Kind: "metric", Connection: "legacy-prometheus", Query: env.ErrorRateQuery, Max: observe.FloatPtr(env.MaxErrorRate), Unit: "ratio", Severity: "critical", Compare: "baseline"})
	}
	if env.LatencyQuery != "" {
		out = append(out, Check{ID: "latency", Title: "延迟", Kind: "metric", Connection: "legacy-prometheus", Query: env.LatencyQuery, Max: observe.FloatPtr(env.MaxLatency), Unit: "s", Severity: "warn", Compare: "baseline"})
	}
	if env.SuccessQuery != "" {
		out = append(out, Check{ID: "success", Title: "业务成功率", Kind: "metric", Connection: "legacy-prometheus", Query: env.SuccessQuery, Min: observe.FloatPtr(env.MinSuccess), Unit: "ratio", Severity: "critical", Compare: "baseline"})
	}
	if p.Loki != "" {
		out = append(out, Check{ID: "logs", Title: "错误日志", Kind: "log", Connection: "legacy-loki", Query: `{service="$service",environment="$environment"}`, Severity: "info", Compare: "baseline"})
	}
	return out
}

func validateObservability(p Platform) error {
	if err := observe.ValidateConnections(p.Connections); err != nil {
		return err
	}
	conns := map[string]Connection{}
	for _, c := range effectiveConnections(p) {
		if _, ok := conns[c.ID]; ok {
			return fmt.Errorf("连接 ID 冲突: %s", c.ID)
		}
		conns[c.ID] = c
	}
	seen := map[string]bool{}
	for i := range p.Environments {
		env := &p.Environments[i]
		if !identity.LabelValue.MatchString(env.Name) || !identity.LabelValue.MatchString(env.Service) {
			return fmt.Errorf("环境 %q 的名称或服务名无效", env.Name)
		}
		if seen[env.Name] {
			return fmt.Errorf("环境名称重复: %s", env.Name)
		}
		seen[env.Name] = true
		if env.WindowMinutes < 1 || env.WindowMinutes > 1440 {
			return fmt.Errorf("环境 %s 的观测窗口须在 1–1440 分钟之间", env.Name)
		}
		for k, v := range env.Labels {
			if !identity.LabelValue.MatchString(k) || !identity.LabelValue.MatchString(v) {
				return fmt.Errorf("环境 %s 的标签 %q 无效", env.Name, k)
			}
		}
		if len(env.Checks) > 32 {
			return fmt.Errorf("环境 %s 最多配置 32 个检查项", env.Name)
		}
		ids := map[string]bool{}
		for j := range env.Checks {
			if err := observe.NormalizeCheck(&env.Checks[j]); err != nil {
				return err
			}
			c := env.Checks[j]
			if ids[c.ID] {
				return fmt.Errorf("环境 %s 的检查项 ID 重复: %s", env.Name, c.ID)
			}
			ids[c.ID] = true
			if err := observe.ValidateCheckSource(c, conns); err != nil {
				return err
			}
		}
		for _, id := range env.Recovery {
			if !ids[id] {
				return fmt.Errorf("环境 %s 的恢复判定引用了未知检查项 %s", env.Name, id)
			}
		}
	}
	return nil
}
