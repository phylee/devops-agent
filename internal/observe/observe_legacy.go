package observe

import (
	"encoding/json"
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
