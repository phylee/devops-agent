package agent

import (
	"database/sql"
	"encoding/json"
	"errors"

	"devops-agent/internal/credential"
)

var errPlatformChanged = errors.New("平台配置已更新，请重新打开配置后再保存")

type CIDraft struct {
	Revision, Repository, GitHubToken string
	CI                                CIConfig
}

func (e *Engine) SaveCI(project string, in CIDraft) error {
	e.platformMu.Lock()
	defer e.platformMu.Unlock()
	p, err := e.readPlatform(project)
	if err != nil {
		return err
	}
	if p.Revision != in.Revision {
		return errPlatformChanged
	}
	p.Repository, p.GitHubToken, p.CI = in.Repository, in.GitHubToken, in.CI
	if p.CI.Provider == "github" {
		p.CI = CIConfig{Provider: "github", Workflow: p.CI.Workflow, Ref: p.CI.Ref}
	}
	return e.validateAndSave(project, p)
}

func (e *Engine) SaveDeployment(project, revision, old string, edit Environment) error {
	e.platformMu.Lock()
	defer e.platformMu.Unlock()
	p, err := e.readPlatform(project)
	if err != nil {
		return err
	}
	if revision != p.Revision {
		return errPlatformChanged
	}
	idx := -1
	for i, v := range p.Environments {
		if v.Name == old {
			idx = i
			break
		}
	}
	if idx < 0 {
		if old != "" {
			return errPlatformChanged
		}
		idx = len(p.Environments)
		p.Environments = append(p.Environments, Environment{Service: edit.Name, WindowMinutes: 10})
	}
	v := &p.Environments[idx]
	v.Name, v.ImageContainer, v.Images = edit.Name, edit.ImageContainer, edit.Images
	v.Kubeconfig, v.KubeContext, v.Manifests = edit.Kubeconfig, edit.KubeContext, edit.Manifests
	return e.validateAndSave(project, p)
}

// Stage credentials alongside the active set. The SQLite revision is the commit
// point. Interrupted promotion is replayed on the next credential read.
const pendingPlatform = "pending-platform"

type stagedCredentials struct {
	Project, Revision string
	Values            map[string]string
	Previous          []string
}

func (s stagedCredentials) apply(all map[string]string) {
	delete(all, pendingPlatform)
	for _, k := range s.Previous {
		delete(all, k)
	}
	for k, v := range s.Values {
		if v == "" {
			delete(all, k)
		} else {
			all[k] = v
		}
	}
}
func (e *Engine) recoverPlatform(all map[string]string) error {
	raw, ok := all[pendingPlatform]
	if !ok {
		return nil
	}
	var stage stagedCredentials
	if json.Unmarshal([]byte(raw), &stage) != nil || stage.Revision == "" {
		return errors.New("平台凭据恢复记录损坏")
	}
	p, err := get[Platform](e, "platform", stage.Project)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	if p.Revision == stage.Revision {
		stage.apply(all)
	} else {
		delete(all, pendingPlatform)
	}
	return credential.WritePrivateJSON(e.tokensPath(), all)
}
func (e *Engine) commitPlatform(project string, p Platform, values map[string]string) error {
	e.tokenMu.Lock()
	defer e.tokenMu.Unlock()
	all, err := e.loadTokens()
	if err != nil {
		return err
	}
	old, err := get[Platform](e, "platform", project)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	stage := stagedCredentials{Project: project, Revision: p.Revision, Values: values}
	for _, c := range old.Connections {
		key := credential.ConnectionTokenKey(project, c.ID)
		stage.Previous = append(stage.Previous, key, key+":headers")
	}
	b, err := json.Marshal(stage)
	if err != nil {
		return err
	}
	all[pendingPlatform] = string(b)
	if err = credential.WritePrivateJSON(e.tokensPath(), all); err != nil {
		return err
	}
	if err = put(e.db, "platform", project, p); err != nil {
		return errors.Join(err, e.recoverPlatform(all))
	}
	stage.apply(all)
	if err = credential.WritePrivateJSON(e.tokensPath(), all); err != nil {
		return errors.New("配置已提交，凭据将在下次读取时恢复，请检查磁盘空间和权限")
	}
	return nil
}
