package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"devops-agent/internal/coding"
	"devops-agent/internal/identity"
	llm "devops-agent/internal/model"
)

type TaskSummary struct {
	AgentID                                                           string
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
	rows, err := e.db.Query(`SELECT id, json_extract(data,'$.Project'), COALESCE(json_extract(data,'$.AgentID'),'builtin'),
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
		if err := rows.Scan(&t.ID, &t.Project, &t.AgentID, &t.Title, &t.Preview, &t.Status, &t.Updated, &t.Problem, &t.ArchivedAt, &t.MessageCount); err != nil {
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
	return e.TaskMessages(project, id, 0)
}

// before is the exclusive absolute message index. Zero selects the latest page.
// Keep historical tool payloads inside SQLite even when paging backwards.
func (e *Engine) TaskMessages(project, id string, before int) (Task, error) {
	if before < 0 {
		return Task{}, errors.New("消息位置无效")
	}
	var meta, page []byte
	var end int
	err := e.db.QueryRow(`WITH selected AS (
 SELECT data,min(json_array_length(data,'$.Messages'),coalesce(nullif(?,0),json_array_length(data,'$.Messages'))) AS stop
 FROM objects WHERE kind='task' AND id=? AND json_extract(data,'$.Project')=?)
 SELECT json_object('Mode',data->'Mode','AgentModels',data->'AgentModels','AgentID',data->'AgentID','Status',data->'Status','Updated',data->'Updated','Problem',data->'Problem',
 'BuildSource',data->'BuildSource','PendingUndone',data->'PendingUndone','History',data->'History','Skill',data->'Skill','ArchivedAt',data->'ArchivedAt','Config',data->'Config','LiveSteps',data->'LiveSteps'),
 stop,(SELECT json_group_array(json_object('Stats',m.value->'Stats','Text',m.value->'Text','Role',m.value->'Role','At',m.value->'At',
 'Recorded',m.value->'Recorded','Regenerated',m.value->'Regenerated','Undone',m.value->'Undone','Files',m.value->'Files','StepsCount',json_array_length(m.value,'$.Steps')) ORDER BY m.key)
 FROM json_each(data,'$.Messages') m WHERE m.key>=stop-40 AND m.key<stop) FROM selected`, before, id, project).Scan(&meta, &end, &page)
	if err != nil {
		return Task{}, err
	}
	var t Task
	if err = json.Unmarshal(meta, &t); err != nil {
		return Task{}, err
	}
	t.ID, t.Project = id, project
	t.AgentID = coding.AgentID(t.AgentID)
	err = json.Unmarshal(page, &t.Messages)
	t.MessageOffset = end - len(t.Messages)
	if before == 0 && t.Status == "运行中" {
		e.liveView(&t)
	}
	if err == nil && before == 0 && len(t.Messages) > 0 && t.Messages[len(t.Messages)-1].Role == "user" {
		t.PendingFiles, err = e.changePaths(id, end)
	}
	return t, err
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
		t.ArchivedAt = identity.Now()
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
	cutoff := at.AddDate(0, 0, -llm.DefaultSettings().RetentionDays).UTC().Format(time.RFC3339Nano)
	predicate := `kind='task' AND COALESCE(json_extract(data,'$.ArchivedAt'),'')!='' AND json_extract(data,'$.ArchivedAt')<? AND COALESCE(json_extract(data,'$.Status'),'') NOT IN ('运行中','待恢复')`
	if _, err = tx.Exec("DELETE FROM events WHERE task IN (SELECT id FROM objects WHERE "+predicate+")", cutoff); err != nil {
		return err
	}
	if _, err = tx.Exec("DELETE FROM objects WHERE "+predicate, cutoff); err != nil {
		return err
	}
	return tx.Commit()
}
