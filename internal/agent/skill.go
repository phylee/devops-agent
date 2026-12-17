package agent

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	llm "devops-agent/internal/model"
	skills "devops-agent/internal/skill"
)

func (e *Engine) SaveSkill(s Skill) (Skill, error) {
	v, err := skills.ParseSkill(s.Document, s.Assets)
	if err != nil {
		return v, err
	}
	return v, put(e.db, "skill", v.Version, v)
}
func (e *Engine) Skills() ([]Skill, error) { return list[Skill](e, "skill") }
func (e *Engine) BindSkill(path, name, version string, enabled bool) error {
	s, err := get[Skill](e, "skill", version)
	if err != nil {
		return err
	}
	if s.Name != name {
		return errors.New("版本与名称不匹配")
	}
	return put(e.db, "skill-binding", path+"\n"+name, Binding{Project: path, Name: name, Version: version, Enabled: enabled})
}
func (e *Engine) Bindings(path string) ([]Binding, error) {
	all, err := list[Binding](e, "skill-binding")
	out := []Binding{}
	for _, b := range all {
		if b.Project == path {
			out = append(out, b)
		}
	}
	return out, err
}
func (e *Engine) UninstallSkill(name string) error {
	_, err := e.db.Exec(`DELETE FROM objects WHERE (kind='skill' OR kind='skill-binding') AND json_extract(data,'$.Name')=?`, name)
	return err
}

// skillByVersion 读取任务创建时固定的 Skill 版本，不再检查当前项目绑定。
func (e *Engine) skillByVersion(name, version string) (Skill, error) {
	if version == "" {
		return Skill{}, errors.New("Skill 版本未固定")
	}
	s, err := get[Skill](e, "skill", version)
	if err != nil {
		return Skill{}, errors.New("Skill 版本已卸载")
	}
	if s.Name != name {
		return Skill{}, errors.New("Skill 版本与名称不匹配")
	}
	return s, nil
}

func (e *Engine) skillFor(path, name, version string) (Skill, error) {
	b, err := get[Binding](e, "skill-binding", path+"\n"+name)
	if err == sql.ErrNoRows || err == nil && !b.Enabled {
		return Skill{}, errors.New("Skill 已禁用或卸载")
	}
	if err != nil {
		return Skill{}, err
	}
	if version == "" {
		version = b.Version
	}
	return get[Skill](e, "skill", version)
}
func (e *Engine) SuggestSkill(project, goal string) (string, error) {
	bs, err := e.Bindings(project)
	if err != nil {
		return "", err
	}
	items := map[string]string{}
	for _, b := range bs {
		if b.Enabled {
			s, err := e.skillFor(project, b.Name, b.Version)
			if err == nil {
				items[b.Name] = s.Description
			}
		}
	}
	if len(items) == 0 {
		return "", nil
	}
	catalog, _ := json.Marshal(items)
	cfg, err := e.Settings()
	if err != nil {
		return "", err
	}
	ctx, c := context.WithTimeout(context.Background(), 30*time.Second)
	defer c()
	name, err := e.Chat(ctx, cfg, []llm.ChatMessage{
		{Role: "system", Content: "Return exactly one name from the supplied catalog that fits the task, or NONE."},
		{Role: "user", Content: goal + "\n" + string(catalog)},
	})
	name = strings.TrimSpace(name)
	if _, ok := items[name]; !ok {
		name = ""
	}
	return name, err
}
