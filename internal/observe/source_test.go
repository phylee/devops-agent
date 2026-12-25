package observe

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

type logFixture struct{ Connection }

func (logFixture) Logs(context.Context, Check, Environment, time.Time, time.Time) (LogResult, error) {
	return LogResult{Total: 1, Lines: []LogLine{{Line: "failure legacy-value header-value"}}}, nil
}

func TestEvidenceRedactsBeforeSummarizing(t *testing.T) {
	src := logFixture{Connection{Kind: "loki", Token: "legacy-value", Headers: map[string]string{"X-Key": "header-value"}}}
	ev := RunEvidence(context.Background(), src, Environment{}, Check{Kind: "log"}, "check", time.Time{}, time.Time{})
	ev.SummarizeLogs(nil)
	if ev.Status != "ok" || !strings.Contains(ev.Preview, "failure") || len(ev.lines) != 1 {
		t.Fatalf("missing log evidence: %+v", ev)
	}
	data, err := json.Marshal(ev)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"legacy-value", "header-value", `"Lines"`} {
		if strings.Contains(string(data), s) || strings.Contains(ev.lines[0].Line, s) {
			t.Fatalf("unexpected data: %s", s)
		}
	}
}
