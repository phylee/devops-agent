package agent

import (
	"context"
	"time"
)

type Platform struct {
	Revision                                                  string `json:",omitempty" yaml:"-"`
	Repository, GitHubToken, Prometheus, Loki, TelemetryToken string
	CI                                                        CIConfig
	Kubeconfig, KubeContext                                   string
	Connections                                               []Connection
	Environments                                              []Environment
}

func (e *Engine) InspectCI(project, input string) (CIReport, error) {
	p, err := e.Platform(project)
	if err != nil {
		return CIReport{}, err
	}
	ctx, c := context.WithTimeout(context.Background(), time.Minute)
	defer c()
	return p.ciClient().InspectCI(ctx, input)
}
