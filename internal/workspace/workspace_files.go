package workspace

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"devops-agent/internal/credential"
	"devops-agent/internal/identity"
)

// editLocal 支持两种精确编辑：指定行（-1 表示最后一个非空行），或唯一文本替换。
func editLocal(root *os.Root, rel string, e *LocalEdit) (string, error) {
	if !SafePath(rel) {
		return "", errors.New("路径无效或属于敏感文件")
	}
	if e.Line == 0 && e.Find == "" {
		return "", errors.New("需要提供 find 或 line")
	}
	f, err := OpenLocalFile(root, rel)
	if err != nil {
		return "", err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return "", err
	}
	if !info.Mode().IsRegular() {
		f.Close()
		return "", errors.New("只能编辑普通文件")
	}
	b, err := io.ReadAll(io.LimitReader(f, 512<<10+1))
	f.Close()
	if err != nil {
		return "", err
	}
	if len(b) > 512<<10 {
		return "", errors.New("文件超过 512 KB，无法编辑")
	}
	if bytes.ContainsRune(b, 0) {
		return "", errors.New("二进制文件不能编辑")
	}
	text, how, err := EditedText(b, e)
	if err != nil {
		return "", err
	}
	if _, err := WriteLocal(root, rel, text); err != nil {
		return "", err
	}
	return "已编辑 " + rel + "（" + how + "）", nil
}

func EditedText(b []byte, e *LocalEdit) (string, string, error) {
	if e.Line == 0 && e.Find == "" {
		return "", "", errors.New("需要提供 find 或 line")
	}
	text := string(b)
	how := "替换 1 处"
	if e.Line != 0 {
		lines := strings.Split(text, "\n")
		idx := -1
		if e.Line > 0 {
			if e.Line > len(lines) {
				return "", "", fmt.Errorf("行号 %d 超出文件范围", e.Line)
			}
			idx = e.Line - 1
			how = fmt.Sprintf("替换第 %d 行", e.Line)
		} else {
			for i := len(lines) - 1; i >= 0; i-- {
				if strings.TrimSpace(lines[i]) != "" {
					idx = i
					break
				}
			}
			if idx < 0 {
				return "", "", errors.New("文件没有非空行")
			}
			how = "替换最后一行"
		}
		lines[idx] = e.Replace
		text = strings.Join(lines, "\n")
	} else {
		n := strings.Count(text, e.Find)
		if n != 1 {
			return "", "", fmt.Errorf("要替换的文本出现 %d 次，必须唯一", n)
		}
		text = strings.Replace(text, e.Find, e.Replace, 1)
	}
	if len(text) > 512<<10 {
		return "", "", errors.New("编辑后文件超过 512 KB")
	}
	return text, how, nil
}

func readLocal(root *os.Root, rel string) (string, error) {
	text, _, err := ReadLocalSnapshot(root, rel)
	return text, err
}

func ReadLocalSnapshot(root *os.Root, rel string) (string, string, error) {
	if !SafePath(rel) {
		return "", "", errors.New("路径无效或属于敏感文件")
	}
	f, err := OpenLocalFile(root, rel)
	if err != nil {
		return "", "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", "", err
	}
	if !info.Mode().IsRegular() {
		return "", "", errors.New("只能读取普通文件")
	}
	b, err := io.ReadAll(io.LimitReader(f, 128001))
	if err != nil {
		return "", "", err
	}
	if len(b) > 128000 {
		return "", "", errors.New("文件超过 128 KB，请分段读取或改用 list")
	}
	if bytes.ContainsRune(b, 0) {
		return "", "", errors.New("二进制文件不能作为上下文")
	}
	return credential.Redact(string(b)), "raw-sha256:" + identity.Digest(b), nil
}

func ListLocal(root *os.Root, rel string) ([]string, error) {
	if rel == "" {
		rel = "."
	}
	if rel != "." && !SafePath(rel) {
		return nil, errors.New("路径无效或属于敏感文件")
	}
	f, err := OpenLocalFile(root, rel)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	entries, err := f.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, entry := range entries {
		name := entry.Name()
		if name == ".git" || !SafePath(name) {
			continue
		}
		if entry.IsDir() {
			name += "/"
		}
		out = append(out, name)
	}
	sort.Strings(out)
	if len(out) > 300 {
		out = append(out[:300], "…（已截断）")
	}
	return out, nil
}
