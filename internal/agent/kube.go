package agent

import (
	"devops-agent/internal/deploy"
)

func (e *Engine) TestKube(project string) (KubeInfo, error) {
	p, err := e.Platform(project)
	if err != nil {
		return KubeInfo{}, err
	}
	k, err := p.clusterConfig().KubeClient()
	if err != nil {
		return KubeInfo{}, err
	}
	return deploy.TestKubeConnection(k)
}

// TestKubeConfig 用表单里填写的 kubeconfig/context 直接测试连接，无需先保存平台配置。
func (e *Engine) TestKubeConfig(kubeconfig, contextName string) (KubeInfo, error) {
	p := Platform{Kubeconfig: kubeconfig, KubeContext: contextName}
	k, err := p.clusterConfig().KubeClient()
	if err != nil {
		return KubeInfo{}, err
	}
	return deploy.TestKubeConnection(k)
}

// TestKubeEnv 用该环境实际解析到的集群配置测试连接。
func (e *Engine) TestKubeEnv(project, name string) (KubeInfo, error) {
	p, err := e.Platform(project)
	if err != nil {
		return KubeInfo{}, err
	}
	env, err := p.environment(name)
	if err != nil {
		return KubeInfo{}, err
	}
	k, err := p.clusterConfig().KubeClientFor(env)
	if err != nil {
		return KubeInfo{}, err
	}
	info, err := deploy.TestKubeConnection(k)
	info.Environment = name
	return info, err
}
