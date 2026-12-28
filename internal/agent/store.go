package agent

import (
	"context"
	"crypto/cipher"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	_ "github.com/mattn/go-sqlite3"

	"devops-agent/internal/coding"
	"devops-agent/internal/coding/acp"
	"devops-agent/internal/coding/codex"
	"devops-agent/internal/credential"
	"devops-agent/internal/identity"
	mcpclient "devops-agent/internal/mcp"
	llm "devops-agent/internal/model"
	pipelines "devops-agent/internal/pipeline"
)

type Engine struct {
	acpAgents  []AgentChoice
	acpProblem string
	live       sync.Map // task ID -> *liveTurn, never persisted
	runtimes   map[string]coding.Runtime
	*llm.Service
	*pipelines.Catalog
	snapshotCipher cipher.AEAD
	lock           *os.File
	db             *sql.DB
	Dir            string
	mu             sync.Mutex
	platformMu     sync.Mutex
	tokenMu        sync.Mutex
	fileLocks      sync.Map
	fileOwners     sync.Map
	workers        map[string]context.CancelFunc
	sessions       map[string]*mcpclient.Connection
	notify         func(string)
	wg             sync.WaitGroup
	closing        bool
}

func Open(dir string, notify func(string)) (*Engine, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(filepath.Join(dir, "agent.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		return nil, fmt.Errorf("工作空间已被另一个客户端占用: %w", err)
	}
	ready := false
	defer func() {
		if !ready {
			lock.Close()
		}
	}()
	db, err := sql.Open("sqlite3", filepath.Join(dir, "agent.sqlite")+"?_busy_timeout=5000&_journal_mode=WAL")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS objects(kind TEXT, id TEXT, data TEXT NOT NULL, PRIMARY KEY(kind,id));
 CREATE TABLE IF NOT EXISTS file_changes(task TEXT NOT NULL,turn INTEGER NOT NULL,path TEXT NOT NULL,body BLOB NOT NULL, PRIMARY KEY(task,turn,path));
 CREATE TRIGGER IF NOT EXISTS delete_task_changes AFTER DELETE ON objects WHEN OLD.kind='task' BEGIN DELETE FROM file_changes WHERE task=OLD.id; END;
 CREATE TABLE IF NOT EXISTS events(seq INTEGER PRIMARY KEY AUTOINCREMENT, task TEXT NOT NULL, at TEXT NOT NULL, message TEXT NOT NULL);
 CREATE INDEX IF NOT EXISTS task_events ON events(task,seq);
 CREATE INDEX IF NOT EXISTS task_project_updated ON objects(json_extract(data,'$.Project'),json_extract(data,'$.Updated') DESC,id DESC) WHERE kind='task';`)
	if err != nil {
		db.Close()
		return nil, err
	}
	if _, err = db.Exec(`UPDATE objects SET data=json_set(data,'$.Status','待恢复') WHERE kind='task' AND json_extract(data,'$.Status')='运行中'`); err != nil {
		db.Close()
		return nil, err
	}
	e := &Engine{runtimes: map[string]coding.Runtime{codex.ID: codex.Runtime{}}, Service: &llm.Service{Dir: dir}, lock: lock, db: db, Dir: dir, workers: map[string]context.CancelFunc{}, sessions: map[string]*mcpclient.Connection{}, notify: notify}
	agents, loadErr := acp.Load(dir)
	if loadErr != nil {
		e.acpProblem = loadErr.Error()
	}
	for _, runtime := range agents {
		e.runtimes[runtime.ID] = runtime
		e.acpAgents = append(e.acpAgents, AgentChoice{runtime.ID, runtime.Name})
	}
	e.Catalog = pipelines.NewCatalog(dir, e.loadCI)
	if err = e.initSnapshots(); err != nil {
		db.Close()
		return nil, err
	}
	if err = e.MigrateModels(); err != nil {
		db.Close()
		return nil, err
	}
	if err = e.pruneArchivedTasks(time.Now()); err != nil {
		db.Close()
		return nil, err
	}
	ready = true
	return e, nil
}
func (e *Engine) Close() {
	e.mu.Lock()
	e.closing = true
	for _, cancel := range e.workers {
		cancel()
	}
	// 关闭会话可能等待子进程退出，摘下指针后放到锁外执行。
	live := make([]*mcpclient.Connection, 0, len(e.sessions))
	for k := range e.sessions {
		live = append(live, e.detach(k))
	}
	e.mu.Unlock()
	for _, c := range live {
		mcpclient.CloseSession(c)
	}
	e.wg.Wait()
	e.db.Close()
	e.lock.Close()
}
func put(db interface {
	Exec(string, ...any) (sql.Result, error)
}, kind, key string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = db.Exec("INSERT INTO objects VALUES(?,?,?) ON CONFLICT(kind,id) DO UPDATE SET data=excluded.data", kind, key, string(b))
	return err
}
func get[T any](e *Engine, kind, key string) (v T, err error) {
	var b string
	err = e.db.QueryRow("SELECT data FROM objects WHERE kind=? AND id=?", kind, key).Scan(&b)
	if err == nil {
		err = json.Unmarshal([]byte(b), &v)
	}
	return
}
func list[T any](e *Engine, kind string) ([]T, error) {
	rows, err := e.db.Query("SELECT data FROM objects WHERE kind=? ORDER BY rowid DESC", kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		var v T
		var b string
		if err = rows.Scan(&b); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(b), &v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (e *Engine) remove(k, key string) error {
	_, err := e.db.Exec("DELETE FROM objects WHERE kind=? AND id=?", k, key)
	return err
}

type Event struct {
	Seq         int64
	At, Message string
}

func (e *Engine) Events(task string, after int64) ([]Event, error) {
	rows, err := e.db.Query("SELECT seq,at,message FROM events WHERE task=? AND seq>? ORDER BY seq LIMIT 250", task, after)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Event{}
	for rows.Next() {
		var v Event
		if err := rows.Scan(&v.Seq, &v.At, &v.Message); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (e *Engine) changed(k string) {
	if e.notify != nil {
		e.notify(k)
	}
}
func (e *Engine) save(t *Task, msg string) error {
	tx, err := e.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	t.updateHistory(false)
	t.Updated = identity.Now()
	if err = put(tx, "task", t.ID, t); err != nil {
		return err
	}
	if _, err = tx.Exec("INSERT INTO events(task,at,message) VALUES(?,?,?)", t.ID, t.Updated, credential.Redact(msg)); err != nil {
		return err
	}
	if err = tx.Commit(); err == nil {
		e.changed(t.ID)
	}
	return err
}
