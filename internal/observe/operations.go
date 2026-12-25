package observe

// Project-owned YAML suggests bindings. Only the user's saved copy can authorize a call.
// Environment 绑定一个 K8s 工作负载。Namespace/WorkloadKind/Workload/Container
// 任一非空即启用 Kubernetes 直连发布。
type Environment struct {
	ImageContainer                                                                    string
	Images                                                                            []string // Reusable deployment image candidates, maintained independently of CI scripts.
	ObservationTimeoutMinutes, RolloutTimeoutMinutes                                  int      `json:",omitempty"`
	BuildWorkflow, PromoteFrom                                                        string
	Name, Service, Ref                                                                string
	Namespace, WorkloadKind, Workload, Container                                      string
	Kubeconfig, KubeContext                                                           string
	Manifests                                                                         []string
	CurrentDigestQuery, ErrorRateQuery, RequestCountQuery, LatencyQuery, SuccessQuery string
	MinRequests, MaxErrorRate, MaxLatency, MinSuccess                                 float64
	WindowMinutes                                                                     int
	// 观测检查项。非空时优先于上面的旧版四条查询字段。
	Checks                 []Check
	Labels                 map[string]string
	Recovery               []string
	AllowAgent, AllowAdhoc bool
}
