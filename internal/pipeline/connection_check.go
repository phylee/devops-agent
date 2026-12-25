package pipeline

import (
	"fmt"
)

func TestPipeline(c PipelineConfig) (string, error) {
	c.trim()
	rows, err := c.history()
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("历史接口可读，解析到 %d 条记录。未调用触发接口。", len(rows)), nil
}
