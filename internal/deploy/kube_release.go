package deploy

import (
	"devops-agent/internal/observe"
)

func KubeDeploy(env observe.Environment) bool {
	return env.Namespace != "" || env.WorkloadKind != "" || env.Workload != "" || env.Container != "" || len(env.Manifests) > 0
}

func ManifestOnly(env observe.Environment) bool {
	return len(env.Manifests) > 0 && env.Container == "" && env.Workload == "" && env.WorkloadKind == ""
}
