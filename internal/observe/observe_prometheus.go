package observe

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"devops-agent/internal/httpclient"
)

func (c Connection) promMetric(ctx context.Context, expr string, at time.Time) ([]metricSample, error) {
	headers := c.AuthHeaders()
	params := url.Values{"query": {expr}, "time": {strconv.FormatInt(at.Unix(), 10)}}
	var res struct {
		Status string `json:"status"`
		Error  string `json:"error"`
		Data   struct {
			Result []struct {
				Metric map[string]string `json:"metric"`
				Value  []json.RawMessage `json:"value"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := doJSON(ctx, http.MethodGet, strings.TrimRight(c.URL, "/")+"/api/v1/query?"+params.Encode(), headers, nil, &res); err != nil {
		return nil, err
	}
	if res.Status != "success" {
		if res.Error != "" {
			return nil, errors.New(httpclient.MaskHeaders(res.Error, headers))
		}
		return nil, errors.New("Prometheus 查询未返回 success")
	}
	out := []metricSample{}
	for _, r := range res.Data.Result {
		if len(r.Value) != 2 {
			continue
		}
		var raw string
		if err := json.Unmarshal(r.Value[1], &raw); err != nil {
			continue
		}
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			continue
		}
		out = append(out, metricSample{Labels: r.Metric, Value: v})
	}
	return out, nil
}
