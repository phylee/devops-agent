package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

type TaskSummary struct {
	ID, Project, Title, Preview, Status, Updated, Problem, ArchivedAt string
	MessageCount                                                      int
}
type TaskPage struct {
	Items   []TaskSummary
	HasMore bool
}

func (e *Engine) TaskSummaries(project string, archived bool, offset int) (TaskPage, error) {
	out := TaskPage{Items: []TaskSummary{}}
	if offset < 0 {
		return out, errors.New("分页位置无效")
	}
	rows, err := e.db.Query(`SELECT id, json_extract(data,'$.Project'),
 COALESCE(substr(json_extract(data,'$.Messages[0].Text'),1,200),''),
 COALESCE(substr(json_extract(data,'$.Summary'),1,300),''),
 COALESCE(json_extract(data,'$.Status'),''), COALESCE(json_extract(data,'$.Updated'),''),
 COALESCE(substr(json_extract(data,'$.Problem'),1,300),''), COALESCE(json_extract(data,'$.ArchivedAt'),''),
 json_array_length(data,'$.Messages') FROM objects
 WHERE kind='task' AND json_extract(data,'$.Project')=? AND json_array_length(data,'$.Messages')>0
 AND (COALESCE(json_extract(data,'$.ArchivedAt'),'')!='')=?
 ORDER BY json_extract(data,'$.Updated') DESC,id DESC LIMIT 31 OFFSET ?`, project, archived, offset)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var t TaskSummary
		if err := rows.Scan(&t.ID, &t.Project, &t.Title, &t.Preview, &t.Status, &t.Updated, &t.Problem, &t.ArchivedAt, &t.MessageCount); err != nil {
			return out, err
		}
		out.Items = append(out.Items, t)
	}
	if len(out.Items) > 30 {
		out.HasMore = true
		out.Items = out.Items[:30]
	}
	return out, rows.Err()
}

// Only the selected conversation crosses the desktop bridge. Historical tool
// output is fetched separately when the user expands a message.
func (e *Engine) TaskView(project, id string) (Task, error) {
	t, err := e.Task(id)
	if err != nil {
		return t, err
	}
	if t.Project != project {
		return Task{}, errors.New("会话不属于当前项目")
	}
	t.IncidentContext = ""
	t.ReadVersions = nil
	for i := range t.Messages {
		t.Messages[i].StepsCount = len(t.Messages[i].Steps)
		t.Messages[i].Steps = nil
	}
	return t, nil
}
func (e *Engine) MessageSteps(project, id string, index int) ([]Step, error) {
	var data []byte
	if index < 0 {
		return nil, errors.New("消息位置无效")
	}
	err := e.db.QueryRow(`SELECT COALESCE(json_extract(data,?), '[]') FROM objects WHERE kind='task' AND id=? AND json_extract(data,'$.Project')=?`, fmt.Sprintf("$.Messages[%d].Steps", index), id, project).Scan(&data)
	if err != nil {
		return nil, err
	}
	var steps []Step
	err = json.Unmarshal(data, &steps)
	return steps, err
}
func (e *Engine) ArchiveTask(project, id string, archived bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.workers[id] != nil {
		return errors.New("请先停止正在运行的会话")
	}
	t, err := e.Task(id)
	if err != nil {
		return err
	}
	if t.Project != project {
		return errors.New("会话不属于当前项目")
	}
	t.ArchivedAt = ""
	if archived {
		t.ArchivedAt = now()
	}
	return e.save(&t, "更新会话归档状态")
}
func (e *Engine) DeleteTask(project, id string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.workers[id] != nil {
		return errors.New("请先停止正在运行的会话")
	}
	t, err := e.Task(id)
	if err != nil {
		return err
	}
	if t.Project != project {
		return errors.New("会话不属于当前项目")
	}
	tx, err := e.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("DELETE FROM events WHERE task=?", id); err != nil {
		return err
	}
	if _, err = tx.Exec("DELETE FROM objects WHERE kind='task' AND id=?", id); err != nil {
		return err
	}
	if err = tx.Commit(); err == nil {
		e.changed(id)
	}
	return err
}

// Explicitly archived conversations expire after 30 days. Active, interrupted
// and unarchived conversations are never removed by retention maintenance.
func (e *Engine) pruneArchivedTasks(at time.Time) error {
	tx, err := e.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	cutoff := at.AddDate(0, 0, -defaultSettings().RetentionDays).UTC().Format(time.RFC3339Nano)
	predicate := `kind='task' AND COALESCE(json_extract(data,'$.ArchivedAt'),'')!='' AND json_extract(data,'$.ArchivedAt')<? AND COALESCE(json_extract(data,'$.Status'),'') NOT IN ('运行中','待恢复')`
	if _, err = tx.Exec("DELETE FROM events WHERE task IN (SELECT id FROM objects WHERE "+predicate+")", cutoff); err != nil {
		return err
	}
	if _, err = tx.Exec("DELETE FROM objects WHERE "+predicate, cutoff); err != nil {
		return err
	}
	return tx.Commit()
}
