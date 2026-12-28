package agent

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/pmezard/go-difflib/difflib"
	"golang.org/x/sys/unix"

	"devops-agent/internal/credential"
	"devops-agent/internal/identity"
	"devops-agent/internal/workspace"
)

type fileImage struct {
	Exists, Directory bool
	Mode              os.FileMode
	Data              []byte
}
type fileChange struct {
	Before, After       fileImage
	Undone, Interrupted bool
}
type FileDiff struct {
	Path, Kind, Patch, Blocked string
	Undone                     bool
}

func (e *Engine) changeLock(project, path string) (string, *sync.Mutex) {
	key := filepath.Join(project, path)
	if resolved, err := filepath.EvalSymlinks(key); err == nil {
		key = resolved
	}
	v, _ := e.fileLocks.LoadOrStore(key, &sync.Mutex{})
	return key, v.(*sync.Mutex)
}
func readImage(root *os.Root, path string) (fileImage, error) {
	var state fileImage
	f, err := workspace.OpenLocalFile(root, path)
	if errors.Is(err, os.ErrNotExist) {
		return state, nil
	}
	if err != nil {
		return state, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return state, err
	}
	state.Exists = true
	state.Mode = info.Mode().Perm()
	if info.IsDir() {
		state.Directory = true
		return state, nil
	}
	if !info.Mode().IsRegular() {
		return state, errors.New("只能修改普通文件")
	}
	state.Data, err = io.ReadAll(io.LimitReader(f, (512<<10)+1))
	if len(state.Data) > 512<<10 {
		return state, errors.New("文件超过 512 KB，无法保存撤销快照")
	}
	return state, err
}
func (s fileImage) same(other fileImage) bool {
	return s.Exists == other.Exists && s.Directory == other.Directory && s.Mode == other.Mode && bytes.Equal(s.Data, other.Data)
}
func (s fileImage) check(root *os.Root, path string) error {
	got, err := readImage(root, path)
	if err != nil || !s.same(got) {
		return fmt.Errorf("%s 已变化或无法安全访问，未覆盖当前内容", path)
	}
	return nil
}
func replaceImage(root *os.Root, path string, from, to fileImage) error {
	if err := from.check(root, path); err != nil {
		return err
	}
	if !to.Exists {
		return workspace.DeleteLocal(root, path)
	}
	dir, name, err := workspace.LocalParent(root, path, true)
	if err != nil {
		return err
	}
	defer dir.Close()
	if to.Directory {
		return unix.Mkdirat(int(dir.Fd()), name, uint32(to.Mode))
	}
	_, err = workspace.StageLocalWrite(dir, to.Mode, func(f *os.File) (int, error) { return f.Write(to.Data) }, func(tmp string) error {
		fd := int(dir.Fd())
		if !from.Exists {
			// Do not replace a file that appeared after preflight.
			return unix.Linkat(fd, tmp, fd, name, 0)
		}
		if err := from.check(root, path); err != nil {
			return err
		}
		return unix.Renameat(fd, tmp, fd, name)
	})
	return err
}

func changeAAD(task string, turn int, path string) []byte {
	return []byte(fmt.Sprintf("file-change:%s:%d:%s", task, turn, path))
}
func (e *Engine) loadChange(task string, turn int, path string) (fileChange, error) {
	var change fileChange
	var body []byte
	err := e.db.QueryRow("SELECT body FROM file_changes WHERE task=? AND turn=? AND path=?", task, turn, path).Scan(&body)
	if err != nil {
		return change, err
	}
	if e.snapshotCipher == nil {
		return change, errors.New("缺少快照密钥")
	}
	raw, err := e.snapshotCipher.Open(nil, nil, body, changeAAD(task, turn, path))
	if err != nil {
		return change, errors.New("文件快照校验失败")
	}
	err = json.Unmarshal(raw, &change)
	return change, err
}
func (e *Engine) putChange(tx *sql.Tx, task string, turn int, path string, c fileChange) error {
	if e.snapshotCipher == nil {
		return errors.New("缺少快照密钥，无法记录文件变更")
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	body := e.snapshotCipher.Seal(nil, nil, raw, changeAAD(task, turn, path))
	_, err = tx.Exec("INSERT OR REPLACE INTO file_changes(task,turn,path,body) VALUES(?,?,?,?)", task, turn, path, body)
	return err
}
func (e *Engine) changePaths(task string, turn int) ([]string, error) {
	rows, err := e.db.Query("SELECT path FROM file_changes WHERE task=? AND turn=? ORDER BY path", task, turn)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var paths []string
	for rows.Next() {
		var path string
		if err = rows.Scan(&path); err != nil {
			return nil, err
		}
		paths = append(paths, path)
	}
	return paths, rows.Err()
}

// turn is the absolute index of the assistant reply, including an unfinished reply.
func (e *Engine) recordChange(ctx context.Context, t *Task, root *os.Root, path string, a agentAction) (string, error) {
	before, err := readImage(root, path)
	if err != nil {
		return "", err
	}
	if before.Exists && t.ReadVersions[path] == "" {
		return "", errors.New("请先读取文件")
	}
	if v := t.ReadVersions[path]; v != "" && (!before.Exists || v != "raw-sha256:"+identity.Digest(before.Data)) {
		return "", errors.New("文件已变化，请重新读取")
	}
	after := before
	msg := ""
	if a.Edit == nil && a.Write == nil && a.Delete != "" {
		if !before.Exists {
			return "", os.ErrNotExist
		}
		after = fileImage{}
	} else {
		if before.Directory {
			return "", errors.New("目标不是普通文件")
		}
		if !before.Exists {
			after.Exists = true
			after.Mode = 0644
		}
		var text string
		if a.Edit != nil {
			if !before.Exists {
				return "", os.ErrNotExist
			}
			var how string
			if len(a.Patch) > 0 {
				text = string(before.Data)
				for _, x := range a.Patch {
					text, _, err = workspace.EditedText([]byte(text), &x)
					if err != nil {
						break
					}
				}
				how = fmt.Sprintf("补丁 %d 处", len(a.Patch))
			} else {
				text, how, err = workspace.EditedText(before.Data, a.Edit)
			}
			if err != nil {
				return "", err
			}
			msg = "已编辑 " + path + "（" + how + "）"
		} else {
			text = a.Write.Content
		}
		if len(text) > 512<<10 || strings.ContainsRune(text, 0) || bytes.IndexByte(before.Data, 0) >= 0 {
			return "", errors.New("仅支持 512 KB 以内的文本文件")
		}
		if before.Exists && len(before.Data) > 0 && strings.TrimSpace(text) == "" && (a.Write == nil || a.Write.Content != "") {
			return "", errors.New("清空文件需要使用显式空内容 write 并确认")
		}
		after.Data = []byte(text)
	}
	turn := len(t.Messages)
	change, err := e.loadChange(t.ID, turn, path)
	if errors.Is(err, sql.ErrNoRows) || err == nil && change.Undone {
		change = fileChange{Before: before}
	} else if err != nil {
		return "", err
	} else if !change.After.same(before) {
		change.Interrupted = true
	}
	change.After = after
	tx, err := e.db.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if err = e.putChange(tx, t.ID, turn, path, change); err != nil {
		return "", err
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err = replaceImage(root, path, before, after); err != nil {
		return "", err
	}
	if err = tx.Commit(); err != nil {
		return "", errors.Join(err, replaceImage(root, path, after, before))
	}
	for i, name := range t.PendingUndone {
		if name == path {
			t.PendingUndone = append(t.PendingUndone[:i], t.PendingUndone[i+1:]...)
			break
		}
	}
	return msg, nil
}

func (e *Engine) changeTask(project, id string, turn int) (Task, error) {
	t, err := e.Task(id)
	if err != nil {
		return t, err
	}
	if t.Project != project || turn < 1 || turn > len(t.Messages) || t.Messages[turn-1].Role != "user" {
		return Task{}, errors.New("会话或轮次不匹配")
	}
	return t, nil
}
func (e *Engine) FileDiff(project, id string, turn int, path string) (FileDiff, error) {
	out := FileDiff{Path: path, Kind: "修改"}
	if _, err := e.changeTask(project, id, turn); err != nil {
		return out, err
	}
	c, err := e.loadChange(id, turn, path)
	if errors.Is(err, sql.ErrNoRows) {
		return out, errors.New("此轮没有文件快照，无法查看差异或撤销")
	}
	if err != nil {
		return out, err
	}
	out.Undone = c.Undone
	if !c.Before.Exists {
		out.Kind = "新增"
	} else if !c.After.Exists {
		out.Kind = "删除"
	}
	if c.Interrupted {
		out.Blocked = "本轮中途有其他修改，无法安全撤销"
	}
	if c.Before.same(c.After) {
		out.Blocked = "文件内容与修改前一致"
	}
	if c.Before.Directory || c.After.Directory {
		out.Patch = "目录变更"
		return out, nil
	}
	if bytes.IndexByte(c.Before.Data, 0) >= 0 {
		out.Patch = "二进制文件，不显示内容"
		return out, nil
	}
	old, newText := credential.Redact(string(c.Before.Data)), credential.Redact(string(c.After.Data))
	lines := func(s string) []string {
		if s == "" {
			return nil
		}
		lines := strings.SplitAfter(s, "\n")
		if lines[len(lines)-1] == "" {
			return lines[:len(lines)-1]
		}
		lines[len(lines)-1] += "\n\\ No newline at end of file\n"
		return lines
	}
	a, b := lines(old), lines(newText)
	if len(a)+len(b) > 20000 {
		out.Patch = "文件行数过多，已省略差异预览"
		return out, nil
	}
	out.Patch, err = difflib.GetUnifiedDiffString(difflib.UnifiedDiff{A: a, B: b, FromFile: "a/" + path, ToFile: "b/" + path, Context: 3})
	if out.Patch == "" {
		out.Patch = "没有可显示的文本差异（敏感字段已隐藏）"
	}
	return out, err
}

func (e *Engine) UndoFiles(project, id string, turn int, only string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.workers[id] != nil {
		return errors.New("请先停止正在运行的会话")
	}
	t, err := e.changeTask(project, id, turn)
	if err != nil {
		return err
	}
	if t.ArchivedAt != "" {
		return errors.New("请先恢复归档会话")
	}
	paths, err := e.changePaths(id, turn)
	if err != nil {
		return err
	}
	if only != "" {
		if !slices.Contains(paths, only) {
			return errors.New("此轮没有该文件的快照")
		}
		paths = []string{only}
	} else if turn < len(t.Messages) && !slices.Equal(paths, t.Messages[turn].Files) {
		return errors.New("文件快照不完整，无法撤销整轮")
	}
	if len(paths) == 0 {
		return errors.New("此轮没有可撤销的快照")
	}
	root, err := os.OpenRoot(project)
	if err != nil {
		return err
	}
	defer root.Close()
	locks := map[string]*sync.Mutex{}
	var keys []string
	for _, path := range paths {
		if !workspace.SafePath(path) {
			return errors.New("文件路径无效")
		}
		key, lock := e.changeLock(project, path)
		if locks[key] == nil {
			locks[key] = lock
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	for _, key := range keys {
		locks[key].Lock()
		defer locks[key].Unlock()
	}
	changes := map[string]fileChange{}
	var pending []string
	for _, path := range paths {
		c, err := e.loadChange(id, turn, path)
		if err != nil {
			return err
		}
		if c.Undone || c.Before.same(c.After) {
			continue
		}
		if c.Interrupted || c.Before.Directory != c.After.Directory && c.Before.Exists && c.After.Exists {
			return fmt.Errorf("%s 存在中途变更，无法安全撤销", path)
		}
		if err = c.After.check(root, path); err != nil {
			return err
		}
		changes[path] = c
		pending = append(pending, path)
	}
	if len(pending) == 0 {
		return errors.New("没有尚未撤销的文件变更")
	}
	tx, err := e.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, path := range pending {
		c := changes[path]
		c.Undone = true
		if err = e.putChange(tx, id, turn, path, c); err != nil {
			return err
		}
		delete(t.ReadVersions, path)
	}
	if turn < len(t.Messages) {
		t.Messages[turn].Undone = append(t.Messages[turn].Undone, pending...)
	} else {
		t.PendingUndone = append(t.PendingUndone, pending...)
	}
	t.History.Total = -1
	if turn < t.History.Through {
		t.History.Summary = ""
	}
	t.updateHistory(false)
	t.Updated = identity.Now()
	if err = put(tx, "task", id, t); err != nil {
		return err
	}
	var applied []string
	rollback := func(cause error) error {
		for i := len(applied) - 1; i >= 0; i-- {
			path := applied[i]
			c := changes[path]
			if err := replaceImage(root, path, c.Before, c.After); err != nil {
				cause = errors.Join(cause, fmt.Errorf("恢复 %s 失败: %w", path, err))
			}
		}
		return cause
	}
	for _, path := range pending {
		c := changes[path]
		if err = replaceImage(root, path, c.After, c.Before); err != nil {
			return rollback(err)
		}
		applied = append(applied, path)
	}
	if err = tx.Commit(); err != nil {
		return rollback(err)
	}
	for _, key := range keys {
		e.fileOwners.Store(key, id)
	}
	e.changed(id)
	return nil
}
