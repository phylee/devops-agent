package agent

import (
	"context"
	"fmt"
	"strings"
	"time"
)

func (e *Engine) RetryCI(project, input, sha string) error {
	p, err := e.Platform(project)
	if err != nil {
		return err
	}
	ctx, c := context.WithTimeout(context.Background(), time.Minute)
	defer c()
	ci, err := p.ciClient().InspectCI(ctx, input)
	if err != nil {
		return err
	}
	if !ci.Current || ci.Run.SHA != sha || ci.Run.Conclusion != "failure" || !strings.Contains(strings.Join(ci.Failures, "\n"), "疑似基础设施故障") {
		return fmt.Errorf("仅可重试最新提交上疑似基础设施故障的失败运行")
	}
	allowed := false
	for _, env := range p.Environments {
		if p.ciClient().Provider() == "jenkins" {
			if ci.Run.Path == p.CI.BuildJobPath(env.BuildWorkflow, env.Ref) && (ci.Run.Branch == "" || ci.Run.Branch == env.Ref) {
				allowed = true
			}
		} else if ci.Run.Path == ".github/workflows/"+env.BuildWorkflow && ci.Run.Branch == env.Ref {
			allowed = true
		}
	}
	if !allowed {
		return fmt.Errorf("该运行未绑定到受信任的构建流程")
	}
	provider := p.ciClient().Provider()
	id := fmt.Sprintf("%s/%s/%d/%s", provider, p.Repository+"|"+p.CI.URL, ci.Run.ID, sha)
	res, err := e.db.Exec(`INSERT OR IGNORE INTO objects(kind,id,data) VALUES('ci-retry',?,'{}')`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("该运行的重试请求已登记，请核对远端记录")
	}
	if provider == "jenkins" {
		return p.ciClient().RetryJenkins(ctx, ci.Run)
	}
	return p.ciClient().GitHub(ctx, "POST", fmt.Sprintf("/actions/runs/%d/rerun-failed-jobs", ci.Run.ID), nil, nil)
}
