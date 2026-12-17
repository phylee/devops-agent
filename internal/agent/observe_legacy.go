package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"

	"devops-agent/internal/credential"
	"devops-agent/internal/httpclient"
)

type Observation struct {
	At, Service, Environment              string
	Minutes                               int
	Digest                                string
	Requests, ErrorRate, Latency, Success float64
	Healthy, Configured                   bool
	Logs                                  json.RawMessage
	Issues                                []string
}

func (p Platform) metric(ctx context.Context, query string, at time.Time) (map[string]string, string, error) {
	if p.Prometheus == "" || query == "" {
		return nil, "", errors.New("未配置指标查询")
	}
	var res struct {
		Status string
		Data   struct {
			Result []struct {
				Metric map[string]string
				Value  []json.RawMessage
			}
		}
	}
	params := url.Values{"query": {query}, "time": {strconv.FormatInt(at.Unix(), 10)}}
	err := httpclient.RequestWithToken(ctx, "GET", strings.TrimRight(p.Prometheus, "/")+"/api/v1/query?"+params.Encode(), p.TelemetryToken, nil, &res)
	if err != nil {
		return nil, "", err
	}
	if res.Status != "success" || len(res.Data.Result) != 1 || len(res.Data.Result[0].Value) != 2 {
		return nil, "", errors.New("指标查询需要返回一条有效样本")
	}
	v := res.Data.Result[0]
	var value string
	err = json.Unmarshal(v.Value[1], &value)
	return v.Metric, value, err
}
func (p Platform) observe(ctx context.Context, env Environment, at time.Time, withLogs bool) Observation {
	o := Observation{At: at.UTC().Format(time.RFC3339), Service: env.Service, Environment: env.Name, Minutes: env.WindowMinutes}
	q := func(raw string) string {
		return strings.NewReplacer("$service", env.Service, "$environment", env.Name, "$window", fmt.Sprintf("%dm", env.WindowMinutes)).Replace(raw)
	}
	if env.CurrentDigestQuery != "" {
		labels, _, err := p.metric(ctx, q(env.CurrentDigestQuery), at)
		if err != nil || !shaDigest.MatchString(labels["digest"]) {
			o.Issues = append(o.Issues, "无法确认运行版本")
		} else {
			o.Digest = labels["digest"]
		}
	}
	o.Configured = env.RequestCountQuery != "" || env.ErrorRateQuery != "" || env.LatencyQuery != "" || env.SuccessQuery != ""
	for _, v := range []struct {
		name, query string
		dest        *float64
	}{{"请求数", env.RequestCountQuery, &o.Requests}, {"错误率", env.ErrorRateQuery, &o.ErrorRate}, {"延迟", env.LatencyQuery, &o.Latency}, {"业务成功率", env.SuccessQuery, &o.Success}} {
		if v.query == "" {
			continue
		}
		_, str, err := p.metric(ctx, q(v.query), at)
		if err == nil {
			*v.dest, err = strconv.ParseFloat(str, 64)
			if math.IsNaN(*v.dest) || math.IsInf(*v.dest, 0) || *v.dest < 0 || ((v.name == "错误率" || v.name == "业务成功率") && *v.dest > 1) {
				err = errors.New("无有效值")
				*v.dest = 0
			}
		}
		if err != nil {
			o.Issues = append(o.Issues, v.name+"："+err.Error())
		}
	}
	if withLogs && p.Loki != "" {
		params := url.Values{"query": {fmt.Sprintf(`{service=%q,environment=%q}`, env.Service, env.Name)}, "start": {strconv.FormatInt(at.Add(-time.Duration(env.WindowMinutes)*time.Minute).UnixNano(), 10)}, "end": {strconv.FormatInt(at.UnixNano(), 10)}, "limit": {"30"}}
		var logs json.RawMessage
		err := httpclient.RequestWithToken(ctx, "GET", strings.TrimRight(p.Loki, "/")+"/loki/api/v1/query_range?"+params.Encode(), p.TelemetryToken, nil, &logs)
		if err != nil {
			o.Issues = append(o.Issues, err.Error())
		} else {
			o.Logs = json.RawMessage(credential.Redact(string(logs)))
		}
	}
	if o.Configured {
		o.Healthy = len(o.Issues) == 0 && o.Requests >= env.MinRequests && o.ErrorRate <= env.MaxErrorRate && o.Success >= env.MinSuccess && o.Latency <= env.MaxLatency
	} else {
		o.Healthy = len(o.Issues) == 0
	}
	return o
}
