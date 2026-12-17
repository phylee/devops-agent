package workspace

type LocalEdit struct {
	Path    string `json:"path"`
	Find    string `json:"find"`
	Replace string `json:"replace"`
	Line    int    `json:"line"`
}
