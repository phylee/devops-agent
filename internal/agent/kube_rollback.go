package agent

import (
	"errors"

	"devops-agent/internal/deploy"
)

type kubeRollback struct {
	ManifestSnapshot                                         []deploy.ManifestFile
	Mode, ManifestCommit, ManifestHash, SourceSHA, SourceRun string
	Manifests                                                []string
}

// kubeRollbackTarget 找到“引入当前版本”的发布，并确认目标镜像正是它的上一版本。
// 清单回退还要找到目标版本的清单快照；没有快照时只能回退到已记录的镜像版本。
func (e *Engine) kubeRollbackTarget(project string, env Environment, image, current, identity string) (kubeRollback, error) {
	history, err := e.Releases(project)
	if err != nil {
		return kubeRollback{}, err
	}
	var cur *Release
	for i := range history {
		v := &history[i]
		if v.TargetIdentity == identity && v.Backend == "k8s" && v.Environment == env.Name && v.State == "已验证" && deploy.SameImage(v.Image, current) {
			cur = v
			break
		}
	}
	if cur == nil {
		return kubeRollback{}, errors.New("当前版本没有对应的已验证发布记录")
	}
	if !deploy.SameImage(cur.PreviousImage, image) {
		return kubeRollback{}, errors.New("回退目标必须是当前版本的上一版本")
	}
	if cur.Mode == "清单" {
		var target *Release
		for i := range history {
			v := &history[i]
			if v.TargetIdentity == identity && v.Backend == "k8s" && v.Environment == env.Name && v.State == "已验证" && v.Mode == "清单" && deploy.SameImage(v.Image, image) && len(v.Manifests) > 0 && (v.ManifestCommit != "" || v.HasSnapshot) {
				target = v
				break
			}
		}
		if target == nil {
			return kubeRollback{}, errors.New("回退目标没有可复用的清单快照")
		}
		if err := e.loadSnapshot(target); err != nil {
			return kubeRollback{}, err
		}
		return kubeRollback{ManifestSnapshot: target.ManifestSnapshot, Mode: "清单", Manifests: append([]string(nil), target.Manifests...), ManifestCommit: target.ManifestCommit, ManifestHash: target.ManifestHash, SourceSHA: target.SourceSHA, SourceRun: target.SourceRun}, nil
	}
	return kubeRollback{Mode: "镜像"}, nil
}
