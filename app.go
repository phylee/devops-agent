package main

import (
	"context"

	"devops-agent/internal/agent"
)

type App struct {
	core *agent.Engine
	ctx  context.Context
}
