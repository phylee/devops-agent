package model

import (
	"sync"
)

type Service struct {
	Dir string
	mu  sync.Mutex
}
