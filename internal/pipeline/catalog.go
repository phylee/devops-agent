package pipeline

import (
	"sync"

	"devops-agent/internal/ci"
)

type Catalog struct {
	dir        string
	pipelineMu sync.Mutex
	loadCI     func(string) (ci.Client, error)
}

func NewCatalog(dir string, loadCI func(string) (ci.Client, error)) *Catalog {
	return &Catalog{dir: dir, loadCI: loadCI}
}
