package agent

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

type JenkinsQueueItem struct {
	State  string
	Number int64
	Run    *Run
}

func (c *jenkinsClient) historyRun(b jenkinsBuild, job, branchName string) Run {
	r := jenkinsRun(b, job, branchName, c.buildURL(c.jobURL(job), b.Number), c.base)
	for _, action := range b.Actions {
		for _, cause := range action.Causes {
			if cause.UserName != "" {
				r.Actor.Login = cause.UserName
			}
		}
	}
	r.CreatedAt = time.UnixMilli(b.Timestamp).UTC().Format(time.RFC3339Nano)

	return r
}

// Only use identifiers to construct requests on the saved Jenkins server.
// Queue and executable URLs supplied by the remote server are never fetched.
func (e *Engine) JenkinsQueue(project string, queueID int64, branch string, number int64) (JenkinsQueueItem, error) {
	var item JenkinsQueueItem
	p, err := e.Platform(project)
	if err != nil {
		return item, err
	}
	return p.jenkinsQueue(queueID, branch, number)
}
func (p Platform) jenkinsQueue(queueID int64, branch string, number int64) (JenkinsQueueItem, error) {
	var item JenkinsQueueItem
	if queueID <= 0 || number < 0 || p.ciProvider() != "jenkins" || !validJobPath(p.CI.Job) {
		return item, errors.New("Jenkins 队列或作业无效")
	}
	c, err := p.jenkins()
	if err != nil {
		return item, err
	}
	job := p.CI.Job
	if p.CI.Multibranch {
		if branch == "" || branch == "." || branch == ".." || strings.ContainsAny(branch, "\x00\r\n") {
			return item, errors.New("分支名无效")
		}
		job += "/" + url.PathEscape(branch)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if number == 0 {
		var q struct {
			ID         int64
			Cancelled  bool
			Executable *struct{ Number int64 }
		}
		endpoint := fmt.Sprintf("%s/queue/item/%d/api/json?tree=%s", c.base, queueID, url.QueryEscape("id,cancelled,executable[number]"))
		err = c.getJSON(ctx, endpoint, &q)
		if errors.Is(err, errJenkinsNotFound) {
			item.State = "missing"
			return item, nil
		}
		if err != nil {
			return item, err
		}
		if q.ID != queueID {
			return item, errors.New("Jenkins 返回的队列 ID 不匹配")
		}
		if q.Cancelled {
			item.State = "cancelled"
			return item, nil
		}
		if q.Executable == nil || q.Executable.Number <= 0 {
			item.State = "queued"
			return item, nil
		}
		number = q.Executable.Number
	}
	item.Number = number
	b, err := c.buildAt(ctx, c.buildURL(c.jobURL(job), number))
	if errors.Is(err, errJenkinsNotFound) {
		item.State = "starting"
		return item, nil
	}
	if err != nil {
		return item, err
	}
	if b.Number != number || b.QueueID != queueID {
		return JenkinsQueueItem{}, errors.New("Jenkins 构建与队列 ID 不匹配")
	}
	r := c.historyRun(b, job, branch)
	item.State, item.Run = r.Status, &r
	return item, nil
}
