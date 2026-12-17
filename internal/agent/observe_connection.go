package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"devops-agent/internal/httpclient"
)

func normalizeConnection(c *Connection) error {
	c.ID = strings.TrimSpace(c.ID)
	c.Name = strings.TrimSpace(c.Name)
	c.Kind = strings.ToLower(strings.TrimSpace(c.Kind))
	c.URL = strings.TrimSpace(c.URL)
	c.Token = strings.TrimSpace(c.Token)
	if err := httpclient.ValidateHeaders(c.Headers, c.Token); err != nil {
		return err
	}
	if c.Tenant != "" && (c.Kind != "loki" || !labelValue.MatchString(c.Tenant) || c.Tenant == "." || c.Tenant == "..") {
		return errors.New("Loki 租户 ID 无效")
	}
	if c.ID == "" {
		c.ID = slug(c.Name)
	}
	if c.ID == "" {
		return errors.New("连接缺少 ID 或名称")
	}
	if !labelValue.MatchString(c.ID) {
		return fmt.Errorf("连接 ID 无效: %s", c.ID)
	}
	if c.Name == "" {
		c.Name = c.ID
	}
	switch c.Kind {
	case "grafana", "elasticsearch", "prometheus", "loki":
	default:
		return fmt.Errorf("连接 %s 的类型无效", c.ID)
	}
	if c.URL == "" {
		return fmt.Errorf("连接 %s 缺少地址", c.ID)
	}
	if err := httpclient.ValidateEndpoint(c.URL); err != nil {
		return fmt.Errorf("连接 %s: %w", c.ID, err)
	}
	switch c.Kind {
	case "grafana":
		if c.Grafana == nil {
			return fmt.Errorf("连接 %s 缺少 Grafana 配置", c.ID)
		}
		if c.Grafana.OrgID < 0 {
			return fmt.Errorf("连接 %s 的 OrgID 无效", c.ID)
		}
		seen := map[string]bool{}
		for i := range c.Grafana.Datasources {
			ds := &c.Grafana.Datasources[i]
			ds.UID = strings.TrimSpace(ds.UID)
			ds.Name = strings.TrimSpace(ds.Name)
			ds.Type = strings.ToLower(strings.TrimSpace(ds.Type))
			if ds.UID == "" || seen[ds.UID] {
				return fmt.Errorf("连接 %s 的数据源 UID 为空或重复", c.ID)
			}
			seen[ds.UID] = true
			if ds.Name == "" {
				ds.Name = ds.UID
			}
			switch ds.Type {
			case "prometheus", "loki":
			default:
				return fmt.Errorf("连接 %s 的数据源 %s 类型无效（Elasticsearch 请直连）", c.ID, ds.UID)
			}
		}
	case "elasticsearch":
		if c.Elastic == nil {
			c.Elastic = &ElasticOptions{}
		}
		c.Elastic.Index = strings.TrimSpace(c.Elastic.Index)
		c.Elastic.TimeField = strings.TrimSpace(c.Elastic.TimeField)
		if c.Elastic.TimeField == "" {
			c.Elastic.TimeField = "@timestamp"
		}
		if !validESIndex(c.Elastic.Index) {
			return fmt.Errorf("连接 %s 的索引模式无效", c.ID)
		}
		if len(c.Elastic.MessageFields) == 0 {
			c.Elastic.MessageFields = []string{"message"}
		}
		for i := range c.Elastic.MessageFields {
			c.Elastic.MessageFields[i] = strings.TrimSpace(c.Elastic.MessageFields[i])
			if c.Elastic.MessageFields[i] == "" {
				return fmt.Errorf("连接 %s 的消息字段为空", c.ID)
			}
		}
		switch strings.ToLower(strings.TrimSpace(c.Elastic.Auth)) {
		case "", "apikey":
			c.Elastic.Auth = "apikey"
		case "basic", "bearer", "none":
		default:
			return fmt.Errorf("连接 %s 的认证方式无效", c.ID)
		}
	}
	return nil
}

func slug(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	dash := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '.' || r == '-' {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	return strings.Trim(b.String(), "-.")
}

func validateConnections(conns []Connection) error {
	seen := map[string]bool{}
	for i := range conns {
		if err := normalizeConnection(&conns[i]); err != nil {
			return err
		}
		if seen[conns[i].ID] {
			return fmt.Errorf("连接 ID 重复: %s", conns[i].ID)
		}
		seen[conns[i].ID] = true
	}
	return nil
}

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
	if err := normalizeConnection(&c); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return c.Test(ctx)
}
