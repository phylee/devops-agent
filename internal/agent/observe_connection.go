package agent

import (
	"context"
	"fmt"
	"time"

	"devops-agent/internal/observe"
)

func (e *Engine) TestConnection(project, id string) error {
	p, err := e.Platform(project)
	if err != nil {
		return err
	}
	for _, c := range effectiveConnections(p) {
		if c.ID == id {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			return c.Test(ctx)
		}
	}
	return fmt.Errorf("未找到连接 %s", id)
}

// TestConnectionConfig 测试尚未保存的连接，供配置表单在保存前验证。
func (e *Engine) TestConnectionConfig(c Connection) error {
	if err := observe.NormalizeConnection(&c); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return c.Test(ctx)
}
