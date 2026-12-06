package agent

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"gopkg.in/yaml.v3"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type Skill struct {
	Requires                             []string `json:",omitempty"`
	Name, Description, Document, Version string
	Assets                               map[string][]byte
}
type Binding struct {
	Project, Name, Version string
	Enabled                bool
}

var skillName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,79}$`)

func ParseSkill(doc string, assets map[string][]byte) (Skill, error) {
	text := strings.ReplaceAll(doc, "\r\n", "\n")
	head, body, ok := strings.Cut(strings.TrimPrefix(text, "---\n"), "\n---\n")
	var meta struct {
		Name, Description string
		Requires          []string `yaml:"requires-tools"`
	}
	if !strings.HasPrefix(text, "---\n") || !ok || yaml.Unmarshal([]byte(head), &meta) != nil || !skillName.MatchString(meta.Name) || strings.TrimSpace(meta.Description) == "" || strings.TrimSpace(body) == "" {
		return Skill{}, errors.New("SKILL.md 需要 name、description 和正文")
	}
	size := len(doc)
	for name, data := range assets {
		if !safePath(name) || name == "SKILL.md" {
			return Skill{}, errors.New("附件路径无效")
		}
		size += len(data)
	}
	if size > 2<<20 {
		return Skill{}, errors.New("Skill 超过 2 MiB")
	}
	if assets == nil {
		assets = map[string][]byte{}
	}
	for _, ref := range meta.Requires {
		server, tool, ok := strings.Cut(ref, "/")
		if !ok || server == "" || tool == "" {
			return Skill{}, errors.New("requires-tools 应使用服务器 ID/工具名")
		}
	}
	s := Skill{Requires: meta.Requires, Name: meta.Name, Description: meta.Description, Document: text, Assets: assets}
	b, err := json.Marshal(s)
	s.Version = digest(b)
	return s, err
}
func PreviewSkill(dir string) (Skill, error) {
	files := map[string][]byte{}
	size := int64(0)
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() || !safePath(rel) {
			return fmt.Errorf("不支持的附件 %s", rel)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		size += info.Size()
		if size > 2<<20 {
			return errors.New("Skill 超过 2 MiB")
		}
		files[rel], err = os.ReadFile(path)
		return err
	})
	if err != nil {
		return Skill{}, err
	}
	doc := string(files["SKILL.md"])
	delete(files, "SKILL.md")
	return ParseSkill(doc, files)
}
func (e *Engine) SaveSkill(s Skill) (Skill, error) {
	v, err := ParseSkill(s.Document, s.Assets)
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
	return put(e.db, "skill-binding", path+"\n"+name, Binding{path, name, version, enabled})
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

// Context includes referenced local text assets only. Executable attachments
// remain inert and external links are never fetched here.
func (s Skill) contextText() string {
	var out strings.Builder
	out.WriteString(s.Document)
	seen := map[string]bool{}
	for _, m := range regexp.MustCompile(`\[[^\]]*\]\(([^)# ]+)(?:#[^)]*)?\)`).FindAllStringSubmatch(s.Document, -1) {
		path := strings.TrimPrefix(m[1], "./")
		if seen[path] || !safePath(path) {
			continue
		}
		ext := strings.ToLower(filepath.Ext(path))
		if ext != ".md" && ext != ".txt" && ext != ".yaml" && ext != ".json" {
			continue
		}
		b, ok := s.Assets[path]
		if !ok || out.Len()+len(b) > 128000 {
			continue
		}
		seen[path] = true
		out.WriteString("\n\n" + path + "\n" + string(b))
	}
	return redact(out.String())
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
	name, err := e.chat(ctx, cfg, []chatMessage{
		{Role: "system", Content: "Return exactly one name from the supplied catalog that fits the task, or NONE."},
		{Role: "user", Content: goal + "\n" + string(catalog)},
	})
	name = strings.TrimSpace(name)
	if _, ok := items[name]; !ok {
		name = ""
	}
	return name, err
}
