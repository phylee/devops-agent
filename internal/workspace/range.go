package workspace

import (
	"context"
	"devops-agent/internal/textutil"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

func ReadRange(root *os.Root, path string, start, end int) (string, string, error) {
	text, v, err := ReadLocalSnapshot(root, path)
	if err != nil {
		return "", "", err
	}
	lines := strings.Split(text, "\n")
	if start < 0 {
		start = max(1, len(lines)+start+1)
	}
	if start == 0 {
		start = 1
	}
	if end == 0 {
		end = len(lines)
	}
	if start > end || start > len(lines) {
		return "", "", errors.New("行号超出文件范围")
	}
	var b strings.Builder
	i := start
	for ; i <= min(end, len(lines)); i++ {
		line := textutil.CutText(lines[i-1], 8192)
		if b.Len()+len(line) > 44000 {
			break
		}
		fmt.Fprintf(&b, "%d | %s\n", i, line)
	}
	return fmt.Sprintf("共 %d 行，本段 %d-%d，后续 %t\n", len(lines), start, i-1, i <= len(lines)) + b.String(), v, nil
}

type Query struct {
	Query, Path, Glob            string
	Regex, IgnoreCase, FileNames bool
	Limit, Offset, ContextLines  int
}

func Search(ctx context.Context, dir string, q Query) (string, error) {
	if len(q.Query) > 200 || q.Query == "" || q.Offset < 0 || q.ContextLines < 0 || q.ContextLines > 5 {
		return "", errors.New("搜索参数无效")
	}
	expr := q.Query
	if !q.Regex {
		expr = regexp.QuoteMeta(expr)
	}
	if q.IgnoreCase {
		expr = "(?i)" + expr
	}
	re, err := regexp.Compile(expr)
	if err != nil {
		return "", err
	}
	p, err := Inspect(dir)
	if err != nil {
		return "", err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	prefix := filepath.Clean(q.Path)
	if prefix != "." && !SafePath(prefix) {
		return "", errors.New("搜索路径无效")
	}
	limit := q.Limit
	if limit <= 0 || limit > 200 {
		limit = 200
	}
	var out strings.Builder
	count := 0
	for _, path := range p.Files {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if !SafePath(path) || prefix != "." && !strings.HasPrefix(path, prefix+"/") && prefix != path {
			continue
		}
		if q.Glob != "" {
			matched, x := filepath.Match(q.Glob, filepath.Base(path))
			if x != nil {
				return "", x
			}
			if !matched {
				continue
			}
		}
		text := path
		if !q.FileNames {
			text, _, err = ReadLocalSnapshot(root, path)
			if err != nil {
				continue
			}
		}
		lines := strings.Split(text, "\n")
		for i, line := range lines {
			if !re.MatchString(line) {
				continue
			}
			count++
			if count <= q.Offset {
				continue
			}
			if count-q.Offset > limit || out.Len() > 32000 {
				return out.String() + fmt.Sprintf("…下一页 offset=%d", count-1), nil
			}
			if q.FileNames {
				out.WriteString(path + "\n")
				continue
			}
			for j := max(0, i-q.ContextLines); j <= min(len(lines)-1, i+q.ContextLines); j++ {
				fmt.Fprintf(&out, "%s:%d:%s\n", path, j+1, textutil.CutText(lines[j], 300))
			}
		}
	}
	if out.Len() == 0 {
		return "没有匹配的内容", nil
	}
	return out.String(), nil
}
