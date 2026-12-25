package agent

import (
	"context"
)

func (e *Engine) DiscoverObservation(c Connection) (ObservationDiscovery, error) {
	return c.Discover(context.Background())
}
