package model

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"devops-agent/internal/credential"
	"devops-agent/internal/httpclient"
	"devops-agent/internal/identity"
)

type ModelProvider struct {
	Protocol           string
	Network            ProviderNetwork
	ID, Endpoint, Name string
	HasAPIKey          bool
	Models             []Model
}

type providerKey struct{ endpoint, key, protocol string }

func (m StoredModel) provider() providerKey {
	return providerKey{strings.TrimRight(m.Endpoint, "/"), m.APIKey, protocolName(m.Protocol)}
}

func (e *Service) ModelProviders() ([]ModelProvider, error) {
	f, err := e.readModels()
	if err != nil {
		return nil, err
	}
	out := []ModelProvider{}
	index := map[string]int{}
	for _, m := range f.Models {
		k := m.ProviderID
		i, ok := index[k]
		if !ok {
			i = len(out)
			index[k] = i
			out = append(out, ModelProvider{Protocol: protocolName(m.Protocol), Network: m.Network, ID: m.ProviderID, Name: m.ProviderName, Endpoint: m.Endpoint, HasAPIKey: m.APIKey != ""})
		}
		out[i].Models = append(out[i].Models, modelView(m))
	}
	return out, nil
}

func (e *Service) SaveProvider(source, endpoint, key string, names []string, defaultName string) error {
	if len(names) == 0 {
		return errors.New("请至少选择一个模型")
	}
	return e.SaveNamedProvider(source, endpoint, key, names, defaultName, "")
}
func (e *Service) RemoveProvider(source string) error {
	if source == "" {
		return errors.New("请选择提供商")
	}
	return e.updateProvider(source, "", "", nil, "", "", "", ProviderNetwork{})
}

func (e *Service) SaveNamedProvider(source, endpoint, key string, names []string, defaultName, providerName string) error {
	return e.ConfigureProvider(source, endpoint, key, names, defaultName, providerName, ProviderNetwork{})
}
func (e *Service) ConfigureProvider(source, endpoint, key string, names []string, defaultName, providerName string, net ProviderNetwork) error {
	return e.ConfigureProtocolProvider(source, endpoint, key, names, defaultName, providerName, "", net)
}
func (e *Service) ConfigureProtocolProvider(source, endpoint, key string, names []string, defaultName, providerName, protocol string, net ProviderNetwork) error {
	if err := validateProtocol(protocol); err != nil {
		return err
	}
	if len(names) == 0 {
		return errors.New("请至少选择一个模型")
	}
	net.Proxy = strings.TrimSpace(net.Proxy)
	if _, err := net.Client(time.Minute); err != nil {
		return err
	}
	return e.updateProvider(source, endpoint, key, names, defaultName, providerName, protocol, net)
}
func (e *Service) updateProvider(source, endpoint, key string, names []string, defaultName, providerName, protocol string, net ProviderNetwork) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	f, err := e.readModels()
	if err != nil {
		return err
	}
	providerName = strings.TrimSpace(providerName)
	providerID := identity.NewID()
	var old providerKey
	if source != "" {
		found := false
		for _, m := range f.Models {
			if m.ProviderID == source || m.ID == source {
				providerID = m.ProviderID
				old = m.provider()
				found = true
				break
			}
		}
		if !found {
			return errors.New("提供商已变更，请刷新设置")
		}
	}
	endpoint = strings.TrimSpace(endpoint)
	key = strings.TrimSpace(key)
	if len(names) > 0 {
		if err := validateModelEndpoint(endpoint); err != nil {
			return err
		}
		if key == "" && old.key != "" {
			if old.endpoint != strings.TrimRight(endpoint, "/") {
				return errors.New("更换地址后请重新输入 API Key")
			}
			key = old.key
		}
		if strings.TrimSpace(key) == "" {
			return errors.New("请输入 API Key")
		}
		if strings.ContainsAny(key, "\r\n") || len(key) > 16384 {
			return errors.New("API Key 格式无效")
		}
	}
	if protocol == "" {
		protocol = protocolName(old.protocol)
	}
	target := providerKey{strings.TrimRight(endpoint, "/"), key, protocol}
	selected := map[string]bool{}
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" {
			return errors.New("模型名不能为空")
		}
		selected[name] = true
	}
	if defaultName != "" && !selected[defaultName] {
		return errors.New("默认模型必须在所选模型中")
	}
	kept := []StoredModel{}
	active := false
	for _, m := range f.Models {
		if source != "" && m.provider() == old {
			if !selected[m.Model] {
				continue
			}
			m.Endpoint, m.APIKey = endpoint, key
			m.ProviderName = providerName
			m.Network = net
			m.Protocol = protocol
			delete(selected, m.Model)
		} else if len(names) > 0 && m.provider() == target {
			return errors.New("该提供商已存在，请编辑已有连接")
		}
		kept = append(kept, m)
		active = active || m.ID == f.Active
	}
	for _, name := range names {
		name = strings.TrimSpace(name)
		if !selected[name] {
			continue
		}
		delete(selected, name)
		kept = append(kept, StoredModel{Protocol: protocol, Network: net, ProviderID: providerID, ProviderName: providerName, ID: identity.NewID(), Name: name, Model: name, Endpoint: endpoint, APIKey: key})
	}
	if defaultName != "" {
		for _, m := range kept {
			if m.provider() == target && m.Model == defaultName {
				f.Active = m.ID
				active = true
				break
			}
		}
	}
	f.Models = kept
	if !active {
		f.Active = ""
		if len(kept) > 0 {
			f.Active = kept[0].ID
		}
	}
	return e.writeModels(f)
}

type providerModel struct{ ID, Name, Model string }
type providerRecord struct {
	Protocol           string
	Network            ProviderNetwork
	ID, Name, Endpoint string
	APIKey             string          `json:"apiKey,omitempty"`
	Models             []providerModel `json:"models"`
}
type providerFile struct {
	Active    string           `json:"active,omitempty"`
	MaxSteps  int              `json:"maxSteps,omitempty"`
	Providers []providerRecord `json:"providers"`
}

func decodeModels(b []byte) (ModelsFile, error) {
	var disk providerFile
	var f ModelsFile
	if json.Unmarshal(b, &disk) != nil {
		return f, errors.New("模型配置文件格式错误")
	}
	if disk.Providers == nil {
		if json.Unmarshal(b, &f) != nil {
			return ModelsFile{}, errors.New("旧模型配置文件格式错误")
		}
		return f, nil
	}
	f.Active, f.MaxSteps = disk.Active, disk.MaxSteps
	for _, p := range disk.Providers {
		if p.ID == "" {
			return ModelsFile{}, errors.New("提供商缺少 ID")
		}
		for _, m := range p.Models {
			f.Models = append(f.Models, StoredModel{Protocol: protocolName(p.Protocol), Network: p.Network, ID: m.ID, Name: m.Name, Model: m.Model, ProviderName: p.Name, ProviderID: p.ID, Endpoint: p.Endpoint, APIKey: p.APIKey})
		}
	}
	return f, nil
}

// Keep the flat legacy API in memory only. A provider owns one credential on disk.
func (e *Service) writeModels(f ModelsFile) error {
	disk := providerFile{Active: f.Active, MaxSteps: f.MaxSteps, Providers: []providerRecord{}}
	groups := map[providerKey]int{}
	for _, m := range f.Models {
		k := m.provider()
		i, ok := groups[k]
		if !ok {
			i = len(disk.Providers)
			groups[k] = i
			disk.Providers = append(disk.Providers, providerRecord{Protocol: k.protocol, ID: identity.NewID(), Endpoint: m.Endpoint, APIKey: m.APIKey})
		}
		p := &disk.Providers[i]
		if m.ProviderID != "" {
			p.ID, p.Name, p.Network = m.ProviderID, m.ProviderName, m.Network
		}
		p.Models = append(p.Models, providerModel{ID: m.ID, Name: m.Name, Model: m.Model})
	}
	return credential.WritePrivateJSON(e.ModelsPath(), disk)
}

type ProviderNetwork struct {
	Proxy          string
	TimeoutSeconds int
}

func (n ProviderNetwork) Client(fallback time.Duration) (*http.Client, error) {
	if n.TimeoutSeconds < 0 || n.TimeoutSeconds > 1800 {
		return nil, errors.New("超时应为 1–1800 秒，留空使用默认值")
	}
	if n.TimeoutSeconds > 0 {
		fallback = time.Duration(n.TimeoutSeconds) * time.Second
	}
	client := &http.Client{Timeout: fallback, CheckRedirect: httpclient.NoRedirect}
	if raw := strings.TrimSpace(n.Proxy); raw != "" {
		u, err := url.Parse(raw)
		if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" && u.Path != "/" || u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "socks5" {
			return nil, errors.New("请填写不含凭据和路径的 HTTP、HTTPS 或 SOCKS5 代理地址")
		}
		tr := http.DefaultTransport.(*http.Transport).Clone()
		tr.Proxy = http.ProxyURL(u)
		tr.DisableKeepAlives = true
		client.Transport = tr
	}
	return client, nil
}
