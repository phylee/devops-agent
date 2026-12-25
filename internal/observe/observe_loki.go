package observe

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

func (c Connection) lokiLogs(ctx context.Context, check Check, env Environment, from, to time.Time) (LogResult, error) {
	headers := c.AuthHeaders()
	params := url.Values{
		"query":     {expandCheckQuery(check.Query, env, from, to)},
		"start":     {strconv.FormatInt(from.UnixNano(), 10)},
		"end":       {strconv.FormatInt(to.UnixNano(), 10)},
		"limit":     {strconv.Itoa(logLineLimit)},
		"direction": {"backward"},
	}
	var res struct {
		Data struct {
			Result []struct {
				Stream map[string]string `json:"stream"`
				Values [][]string        `json:"values"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := doJSON(ctx, http.MethodGet, strings.TrimRight(c.URL, "/")+"/loki/api/v1/query_range?"+params.Encode(), headers, nil, &res); err != nil {
		return LogResult{}, err
	}
	lines := []LogLine{}
	for _, stream := range res.Data.Result {
		for _, row := range stream.Values {
			if len(row) < 2 {
				continue
			}
			ns, _ := strconv.ParseInt(row[0], 10, 64)
			lines = append(lines, LogLine{At: time.Unix(0, ns).UTC().Format(time.RFC3339Nano), Level: stream.Stream["level"], Line: row[1]})
			if len(lines) >= logLineLimit {
				break
			}
		}
		if len(lines) >= logLineLimit {
			break
		}
	}
	return LogResult{Lines: lines, Total: len(lines), Truncated: len(lines) >= logLineLimit}, nil
}
