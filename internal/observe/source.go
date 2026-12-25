package observe

import (
	"context"
	"time"
)

// Source supplies observations without exposing connection credentials to the analysis code.
type Source interface {
	SourceKind() string
	Metric(context.Context, Check, Environment, time.Time, time.Time) (float64, map[string]string, int, error)
	Logs(context.Context, Check, Environment, time.Time, time.Time) (LogResult, error)
	Changes(context.Context, time.Time, time.Time) ([]ChangeEvent, error)
	Discover(context.Context) (ObservationDiscovery, error)
	RedactLog(string) string
}

func (c Connection) SourceKind() string { return c.Kind }
