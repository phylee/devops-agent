package workspace

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"devops-agent/internal/textutil"
)

func RepoOverview(project, base string) (string, error) {
	p, err := Inspect(project)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("项目目录: " + p.Path + "\n")
	if p.Git {
		if base == "" {
			b.WriteString("Git 基线: （仓库还没有提交）\n")
		} else {
			b.WriteString("Git 基线: " + base + "\n")
		}
		b.WriteString("当前工作区改动:\n")
		changes := visibleStatus(p.Changes)
		if changes == "" {
			b.WriteString("（无）\n")
		} else {
			b.WriteString(textutil.CutText(changes, 4000) + "\n")
		}
		b.WriteString("已跟踪文件（最多 500 个）:\n")
	} else {
		b.WriteString("版本控制: 无（普通目录，没有 Git 基线和工作区改动）\n")
		b.WriteString("目录内文件（最多 500 个，跳过隐藏目录和依赖目录）:\n")
	}
	if len(p.Files) == 0 {
		b.WriteString("（空目录，或用 list 查看）\n")
	}
	for i, name := range p.Files {
		if i >= 500 {
			b.WriteString("…（更多文件请用 list）\n")
			break
		}
		b.WriteString(name + "\n")
	}
	return b.String(), nil
}

// visibleStatus 从 git status 输出中剔除敏感或非法路径，避免文件名进入模型上下文。
func visibleStatus(raw string) string {
	lines := []string{}
	for _, line := range strings.Split(raw, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		path := strings.TrimSpace(line)
		if len(line) > 3 {
			path = strings.TrimSpace(line[3:])
		}
		path = strings.Trim(path, "\"")
		if i := strings.Index(path, " -> "); i >= 0 {
			path = strings.Trim(strings.TrimSpace(path[i+4:]), "\"")
		}
		if !SafePath(path) {
			continue
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

// searchLocal 通过 git grep 搜索文本文件；普通目录退化为有上限的本地遍历搜索。
func SearchLocal(ctx context.Context, project, query string) (string, error) {
	query = strings.TrimSpace(query)
	if len(query) < 2 {
		return "", errors.New("搜索词至少两个字符")
	}
	if len(query) > 200 {
		return "", errors.New("搜索词过长")
	}
	out, err := Git(ctx, project, nil, "grep", "-n", "-I", "-F", "--untracked", "--no-color", "-e", query)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
			return "没有匹配的内容", nil
		}
		return searchFiles(ctx, project, query)
	}
	lines := []string{}
	for _, line := range strings.Split(out, "\n") {
		if line == "" {
			continue
		}
		if i := strings.Index(line, ":"); i <= 0 || !SafePath(line[:i]) {
			continue
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return "没有匹配的内容", nil
	}
	return textutil.CutText(strings.Join(lines, "\n"), 16384), nil
}

const (
	maxSearchFiles   = 5000
	maxSearchMatches = 200
)

// searchFiles 在没有 Git 的普通目录里按行搜索文本文件，跳过隐藏目录、依赖产物和敏感路径。
func searchFiles(ctx context.Context, dir, query string) (string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	matches := []string{}
	scanned, truncated := 0, false
	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		rel, relErr := filepath.Rel(dir, path)
		if relErr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if rel == "." {
			return nil
		}
		if d.IsDir() {
			if strings.HasPrefix(d.Name(), ".") || skippedTreeDirs[d.Name()] {
				return fs.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 || !SafePath(rel) {
			return nil
		}
		if scanned >= maxSearchFiles {
			truncated = true
			return fs.SkipAll
		}
		info, infoErr := d.Info()
		if infoErr != nil || !info.Mode().IsRegular() || info.Size() > 512<<10 {
			return nil
		}
		f, readErr := OpenLocalFile(root, rel)
		if readErr != nil {
			return nil
		}
		b, readErr := io.ReadAll(io.LimitReader(f, (512<<10)+1))
		f.Close()
		if readErr != nil || len(b) > 512<<10 || bytes.ContainsRune(b, 0) {
			return nil
		}
		scanned++
		if !bytes.Contains(b, []byte(query)) {
			return nil
		}
		for i, line := range strings.Split(string(b), "\n") {
			if !strings.Contains(line, query) {
				continue
			}
			matches = append(matches, fmt.Sprintf("%s:%d:%s", rel, i+1, textutil.CutText(strings.TrimSpace(line), 240)))
			if len(matches) >= maxSearchMatches {
				truncated = true
				return fs.SkipAll
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if len(matches) == 0 {
		return "没有匹配的内容", nil
	}
	out := strings.Join(matches, "\n")
	if truncated {
		out += "\n…（结果已截断）"
	}
	return textutil.CutText(out, 16384), nil
}

var skippedTreeDirs = map[string]bool{
	"node_modules": true, "vendor": true, "dist": true, "build": true,
	".next": true, ".cache": true, "target": true, "Pods": true,
	"DerivedData": true, ".idea": true, ".vscode": true,
}

// treeLocal 返回目录的缩进结构，供模型快速了解项目布局；跳过依赖、构建产物和敏感路径。
func TreeLocal(root *os.Root, base string, depth int) (string, error) {
	if base == "" {
		base = "."
	}
	if base != "." && !SafePath(base) {
		return "", errors.New("路径无效或属于敏感文件")
	}
	if depth <= 0 {
		depth = 3
	}
	if depth > 5 {
		depth = 5
	}
	var b strings.Builder
	count := 0
	truncated := false
	var walk func(rel string, level int) error
	walk = func(rel string, level int) error {
		f, err := OpenLocalFile(root, rel)
		if err != nil {
			return err
		}
		entries, err := f.ReadDir(-1)
		f.Close()
		if err != nil {
			return err
		}
		sort.Slice(entries, func(i, j int) bool {
			if entries[i].IsDir() != entries[j].IsDir() {
				return entries[i].IsDir()
			}
			return entries[i].Name() < entries[j].Name()
		})
		for _, entry := range entries {
			if count >= 400 {
				truncated = true
				return nil
			}
			name := entry.Name()
			child := name
			if rel != "." {
				child = rel + "/" + name
			}
			if name == ".git" || !SafePath(child) || entry.Type()&os.ModeSymlink != 0 {
				continue
			}
			if entry.IsDir() {
				if skippedTreeDirs[name] {
					continue
				}
				b.WriteString(strings.Repeat("  ", level) + name + "/\n")
				count++
				if level+1 < depth {
					if err := walk(child, level+1); err != nil {
						return err
					}
				}
			} else {
				b.WriteString(strings.Repeat("  ", level) + name + "\n")
				count++
			}
		}
		return nil
	}
	if err := walk(base, 0); err != nil {
		return "", err
	}
	if count == 0 {
		return "（空目录）", nil
	}
	if truncated {
		b.WriteString("…（已截断，最多 400 项）\n")
	}
	return b.String(), nil
}
