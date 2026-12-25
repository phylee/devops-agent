package observe

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"devops-agent/internal/textutil"
)

func BuildFindings(env Environment, checks []Check, evs []Evidence, bases map[string]Evidence) ([]Finding, bool, bool, bool) {
	byCheck := map[string]Evidence{}
	for _, ev := range evs {
		byCheck[ev.Check] = ev
	}
	findings := []Finding{}
	degraded, missing, recovered := false, false, false
	add := func(check Check, status, title, value, baseline, reason string, evidenceID string) {
		findings = append(findings, Finding{
			ID: fmt.Sprintf("%s.%d", check.ID, len(findings)), Check: check.ID, Title: title,
			Severity: check.Severity, Status: status, Value: value, Baseline: baseline, Reason: reason,
			Evidence: []string{evidenceID},
		})
	}
	for _, check := range checks {
		ev, ok := byCheck[check.ID]
		if !ok {
			continue
		}
		important := check.Severity != "info"
		if ev.Status != "ok" {
			if check.Kind == "log" && ev.Status == "empty" {
				continue
			}
			if important {
				missing = true
			}
			reason := strings.Join(ev.Issues, "；")
			if reason == "" {
				reason = "未取得有效证据"
			}
			add(check, "unknown", check.Title+" 证据不足", ev.Value, "", reason, ev.ID)
			continue
		}
		switch check.Kind {
		case "metric", "version":
			value, _ := strconv.ParseFloat(ev.Value, 64)
			breach := false
			reason := ""
			if check.Kind == "version" {
				if check.Compare == "baseline" {
					if base, ok := bases[check.ID]; ok && base.Status == "ok" && base.Value != "" && base.Value != ev.Value {
						add(check, "suspect", "运行版本在窗口内变化", ev.Value, base.Value, "相邻窗口 digest 不同，变更相关性待验证", ev.ID)
					}
				}
			} else {
				if check.Max != nil && value > *check.Max {
					breach = true
					reason = fmt.Sprintf("当前值 %s 超过上限 %s", ev.Value, strconv.FormatFloat(*check.Max, 'f', -1, 64))
				}
				if check.Min != nil && value < *check.Min {
					breach = true
					if reason != "" {
						reason += "；"
					}
					reason += fmt.Sprintf("当前值 %s 低于下限 %s", ev.Value, strconv.FormatFloat(*check.Min, 'f', -1, 64))
				}
			}
			if breach {
				if check.Severity != "info" {
					degraded = true
				}
				baseline := ""
				if base, ok := bases[check.ID]; ok {
					baseline = base.Value
				}
				if baseline != "" {
					reason += "；基线 " + baseline
				}
				add(check, "breach", check.Title+" 越过阈值", ev.Value, baseline, reason, ev.ID)
			} else if check.Kind != "version" {
				if base, ok := bases[check.ID]; ok {
					if base.Status == "ok" && breachValue(check, base.Value) {
						if len(env.Recovery) == 0 || ContainsString(env.Recovery, check.ID) {
							recovered = true
						}
						add(check, "recovered", check.Title+" 已恢复", ev.Value, base.Value, "基线窗口越界，当前窗口回到阈值内", ev.ID)
					} else if base.Status != "ok" {
						add(check, "info", "基线证据不可用", ev.Value, "", strings.Join(base.Issues, "；"), ev.ID)
					} else if changedEnough(ev.Value, base.Value) {
						add(check, "suspect", check.Title+" 相对基线变化", ev.Value, base.Value, "变化幅度超过 50%，需要结合日志与变更判断", ev.ID)
					}
				}
			}
		case "log":
			total, _ := strconv.Atoi(ev.Value)
			if total > 0 {
				status := "suspect"
				if check.Severity == "critical" {
					status = "breach"
					degraded = true
				}
				baseline := ""
				if base, ok := bases[check.ID]; ok {
					baseline = base.Value
				}
				add(check, status, fmt.Sprintf("%s 命中 %d 条", check.Title, total), ev.Value, baseline, "窗口内存在匹配日志，查看签名与样例", ev.ID)
				for _, sig := range ev.Signatures {
					if sig.New && len(findings) < 12 {
						add(check, "info", "新增日志签名", strconv.Itoa(sig.Count), "", textutil.CutText(sig.Pattern, 300), ev.ID)
						break
					}
				}
			}
		case "change":
			if ev.Samples > 0 {
				add(check, "info", fmt.Sprintf("窗口内有 %d 个变更", ev.Samples), ev.Value, "", "发布/注解与异常时间重合时，按变更相关性排查", ev.ID)
			}
		}
	}
	sort.SliceStable(findings, func(i, j int) bool {
		return severityRank(findings[i].Severity) > severityRank(findings[j].Severity)
	})
	return findings, degraded, missing, recovered
}

func breachValue(check Check, raw string) bool {
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return false
	}
	if check.Max != nil && v > *check.Max {
		return true
	}
	if check.Min != nil && v < *check.Min {
		return true
	}
	return false
}

func changedEnough(a, b string) bool {
	x, err1 := strconv.ParseFloat(a, 64)
	y, err2 := strconv.ParseFloat(b, 64)
	if err1 != nil || err2 != nil || y == 0 {
		return false
	}
	return math.Abs(x-y)/math.Abs(y) > 0.5
}

func ContainsString(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}

func severityRank(s string) int {
	switch s {
	case "critical":
		return 3
	case "warn":
		return 2
	case "info":
		return 1
	}
	return 0
}

func IncidentSummary(v Incident) string {
	switch v.Verdict {
	case "degraded":
		for _, f := range v.Findings {
			if f.Status == "breach" {
				return fmt.Sprintf("%s 在最近 %d 分钟出现异常：%s", v.Environment, v.WindowMinutes, f.Title)
			}
		}
		return fmt.Sprintf("%s 在最近 %d 分钟出现异常", v.Environment, v.WindowMinutes)
	case "unknown":
		return "关键证据缺失，无法判定环境是否健康"
	case "recovered":
		return "异常指标已回到阈值内，基线窗口曾越界"
	default:
		return "所有必需检查通过"
	}
}

func NextChecks(checks []Check, evs []Evidence, bases map[string]Evidence, degraded, missing, recovered bool) []string {
	out := []string{}
	seen := map[string]bool{}
	add := func(s string) {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	if missing {
		names := []string{}
		for _, check := range checks {
			for _, ev := range evs {
				if ev.Check == check.ID && ev.Status != "ok" && check.Severity != "info" {
					names = append(names, check.Title)
				}
			}
		}
		add("补查失败或无数据的检查项：" + strings.Join(names, "、"))
	}
	versionChanged := false
	for _, check := range checks {
		if check.Kind == "version" {
			if base, ok := bases[check.ID]; ok && base.Status == "ok" {
				for _, ev := range evs {
					if ev.Check == check.ID && ev.Value != base.Value {
						versionChanged = true
					}
				}
			}
		}
	}
	if versionChanged {
		add("对比新旧实例的同一路由，核对变更前错误是否已存在")
		add("评估回退到上一个已验证摘要，或前向修复")
	}
	for _, ev := range evs {
		title := strings.ToLower(ev.Title)
		if ev.Status == "ok" && strings.Contains(title, "错误") {
			add("按路由、实例和状态码拆分错误率，确认影响范围")
		}
		if ev.Status == "ok" && (strings.Contains(title, "延迟") || strings.Contains(title, "耗时")) {
			add("检查下游依赖、连接池与数据库慢查询")
		}
		for _, sig := range ev.Signatures {
			if sig.New {
				add("按新增日志签名定位代码入口：" + textutil.CutText(sig.Pattern, 120))
				break
			}
		}
	}
	if degraded {
		add("扩展时间窗并补充日志/指标检查，确认是否已恢复")
	}
	if len(out) == 0 {
		add("保持观察；若指标异常，补充日志检查或扩大时间窗")
	}
	return out
}
