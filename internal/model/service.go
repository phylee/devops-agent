package model

import (
	"sync"
)

type Service struct {
	noStream sync.Map
	Dir      string
	mu       sync.Mutex
}
