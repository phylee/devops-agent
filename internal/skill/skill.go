package skill

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	yaml "gopkg.in/yaml.v3"

	"devops-agent/internal/credential"
	"devops-agent/internal/identity"
	"devops-agent/internal/workspace"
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
		if !workspace.SafePath(name) || name == "SKILL.md" {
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
	s.Version = identity.Digest(b)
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
		if !d.Type().IsRegular() || !workspace.SafePath(rel) {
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

// Context includes referenced local text assets only. Executable attachments
// remain inert and external links are never fetched here.
func (s Skill) ContextText() string {
	var out strings.Builder
	out.WriteString(s.Document)
	seen := map[string]bool{}
	for _, m := range regexp.MustCompile(`\[[^\]]*\]\(([^)# ]+)(?:#[^)]*)?\)`).FindAllStringSubmatch(s.Document, -1) {
		path := strings.TrimPrefix(m[1], "./")
		if seen[path] || !workspace.SafePath(path) {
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
	return credential.Redact(out.String())
}
