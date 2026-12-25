package observe

// Connection 是一个只读观测入口。认证请求头和旧 Token 保存在本地凭据文件里，不进入 SQLite。
type Connection struct {
	ID, Name, Kind string // grafana | elasticsearch | prometheus | loki
	URL, Token     string
	Headers        map[string]string `json:",omitempty" yaml:"-"`
	Tenant         string            `json:",omitempty" yaml:"-"`
	Grafana        *GrafanaOptions
	Elastic        *ElasticOptions
}

type GrafanaOptions struct {
	OrgID       int
	Datasources []GrafanaDatasource
}

type GrafanaDatasource struct {
	UID, Name, Type string // type: prometheus | loki
}

type ElasticOptions struct {
	Index            string
	TimeField        string
	MessageFields    []string
	LevelField       string
	ServiceField     string
	EnvironmentField string
	Auth             string // apikey | basic | bearer | none
}

// Check 是环境里的一条取证项。Query 为手写 PromQL / LogQL / ES DSL。
type Check struct {
	ID, Title    string
	Kind         string // metric | log | change | version
	Connection   string
	Datasource   string
	Query        string
	Unit, Reduce string
	Min, Max     *float64
	Severity     string // critical | warn | info
	Compare      string // baseline | none
}

type ObservabilityInput struct {
	Revision     string
	Connections  []Connection
	Environments []EnvironmentObservation
}

type EnvironmentObservation struct {
	Name, Service          string
	WindowMinutes          int
	Labels                 map[string]string
	Checks                 []Check
	Recovery               []string
	AllowAgent, AllowAdhoc bool
}

type ObservedEnvironment struct {
	Name, Service          string
	WindowMinutes          int
	Labels                 map[string]string
	Checks                 []Check
	Recovery               []string
	AllowAgent, AllowAdhoc bool
	Deploy                 bool
}

type ObservabilityView struct {
	Revision     string
	Connections  []Connection
	Environments []ObservedEnvironment
}

type LogSignature struct {
	Pattern, Sample, First, Last string
	Count, Baseline              int
	New                          bool
}

type Evidence struct {
	ID, Check, Title, Kind, Source string
	From, To, QueryHash, Status    string
	Value, Baseline, Unit          string
	Samples                        int
	Truncated                      bool
	Issues                         []string
	Preview                        string
	Signatures                     []LogSignature
	Query                          string

	lines []LogLine
}

type Finding struct {
	ID, Check, Title, Severity, Status string
	Value, Baseline, Reason            string
	Evidence                           []string
}

type ChangeEvent struct {
	At, Kind, Title, Ref, URL, Source string
}

type Incident struct {
	ID, Project, Environment, Service string
	Started, Finished                 string
	WindowMinutes                     int
	Verdict, Summary                  string
	Findings                          []Finding
	Evidence                          []Evidence
	Timeline                          []ChangeEvent
	NextChecks                        []string
	RelatedReleases                   []string
	Question, Analysis                string `json:",omitempty"`
}
