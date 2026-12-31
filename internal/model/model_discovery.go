package model

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"devops-agent/internal/httpclient"
	"devops-agent/internal/identity"
)

// ModelList 从模型端点读取可用模型名称，供设置页选择。
// apiKey 为空时，若 modelID 对应已保存的配置则复用其密钥。
func (e *Service) ModelList(endpoint, modelID, apiKey string) ([]string, error) {
	return e.FetchModels(endpoint, modelID, apiKey, ProviderNetwork{})
}
func (e *Service) FetchModels(endpoint, modelID, apiKey string, network ProviderNetwork) ([]string, error) {
	return e.FetchProtocolModels(endpoint, modelID, apiKey, "", network)
}
func (e *Service) FetchProtocolModels(endpoint, modelID, apiKey, protocol string, network ProviderNetwork) ([]string, error) {
	if err := validateProtocol(protocol); err != nil {
		return nil, err
	}
	endpoint = strings.TrimSpace(endpoint)
	if err := validateModelEndpoint(endpoint); err != nil {
		return nil, err
	}
	token := strings.TrimSpace(apiKey)
	if (token == "" || protocol == "") && modelID != "" {
		f, err := e.readModels()
		if err != nil {
			return nil, err
		}
		for _, m := range f.Models {
			if m.ID != modelID && m.ProviderID != modelID {
				continue
			}
			if token == "" && strings.TrimRight(m.Endpoint, "/") != strings.TrimRight(endpoint, "/") {
				return nil, errors.New("更换地址后请重新输入 API Key")
			}
			if token == "" {
				token = m.APIKey
			}
			if protocol == "" {
				protocol = m.Protocol
			}
			break
		}
	}
	if strings.TrimSpace(token) == "" {
		return nil, errors.New("请输入 API Key")
	}
	client, err := network.Client(25 * time.Second)
	if err != nil {
		return nil, err
	}
	url := modelAPIURL(endpoint, "/models")
	var data struct{ Data []struct{ ID string } }
	if err := httpclient.RequestWithHeaders(context.Background(), client, "GET", url, modelHeaders(protocol, token), nil, &data); err != nil {
		fmt.Fprintf(os.Stderr, "model list %s failed: %v\n", url, err)
		return nil, fmt.Errorf("获取模型列表失败: %w", err)
	}
	ids := []string{}
	for _, m := range data.Data {
		if id := strings.TrimSpace(m.ID); id != "" {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	fmt.Fprintf(os.Stderr, "model list %s: %d models\n", url, len(ids))
	return ids, nil
}

// modelToken 返回指定模型配置中的凭据。
func (e *Service) ModelToken(modelID, endpoint string) (string, error) {
	m, err := e.connectionModel(modelID, endpoint)
	return m.APIKey, err
}
func (e *Service) connectionModel(modelID, endpoint string) (StoredModel, error) {
	f, err := e.readModels()
	if err != nil {
		return StoredModel{}, err
	}
	var found *StoredModel
	for i := range f.Models {
		if modelID != "" && f.Models[i].ID == modelID {
			found = &f.Models[i]
			break
		}
		if modelID == "" && f.Models[i].Endpoint == endpoint {
			found = &f.Models[i]
			break
		}
	}
	if found == nil {
		return StoredModel{}, errors.New("模型配置已删除，请重新选择")
	}
	if found.Endpoint != endpoint {
		return StoredModel{}, errors.New("模型连接已变更，请重试")
	}
	return *found, nil
}

// ImportModels saves a selection from one endpoint in a single file replacement.
func (e *Service) ImportModels(endpoint, source, key string, names []string) error {
	endpoint = strings.TrimSpace(endpoint)
	key = strings.TrimSpace(key)
	if err := validateModelEndpoint(endpoint); err != nil {
		return err
	}
	if len(names) == 0 {
		return errors.New("请勾选模型")
	}
	if strings.ContainsAny(key, "\r\n") || len(key) > 16384 {
		return errors.New("API Key 格式无效")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	f, err := e.readModels()
	if err != nil {
		return err
	}
	if source != "" && key == "" {
		found := false
		for _, m := range f.Models {
			if m.ID == source && strings.TrimRight(m.Endpoint, "/") == strings.TrimRight(endpoint, "/") {
				key = m.APIKey
				found = true
				break
			}
		}
		if !found {
			return errors.New("请重新输入该地址的 API Key")
		}
	}
	seen := map[string]bool{}
	for _, m := range f.Models {
		if strings.TrimRight(m.Endpoint, "/") == strings.TrimRight(endpoint, "/") && m.APIKey == key {
			seen[m.Model] = true
		}
	}
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" {
			return errors.New("模型名称不能为空")
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		m := StoredModel{ID: identity.NewID(), Name: name, Endpoint: endpoint, Model: name, APIKey: key}
		f.Models = append(f.Models, m)
		if f.Active == "" {
			f.Active = m.ID
		}
	}
	return e.writeModels(f)
}
