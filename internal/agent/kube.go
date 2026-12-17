package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/discovery/cached/memory"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/restmapper"
	"k8s.io/client-go/tools/clientcmd"

	"devops-agent/internal/identity"
)

// KubeInfo 是“测试连接”返回的只读信息，不包含任何凭据。
type KubeInfo struct {
	Environment, Context, Cluster, Version, Namespace string
	Namespaces                                        []string
}

// WorkloadStatus 汇总工作负载在集群中的实际状态。镜像摘要优先从 Pod 状态读取，
// 因为镜像引用可能只是 tag，而 Pod 的 imageID 会带出实际拉取的摘要。
type WorkloadStatus struct {
	Kind, Namespace, Name, Container string
	Image, Digest                    string
	Generation, ObservedGeneration   int64
	Desired, Updated, Ready          int32
	Available, Unavailable           int32
	Complete, Failed                 bool
	Message                          string
	Pods                             []PodStatus
}

type PodStatus struct {
	Name, Phase, Image, Digest, Waiting, Message string
}

// workloadRef 指向清单中的一个工作负载，用于发布核对。
type workloadRef struct {
	Kind, Namespace, Name, Container string
}

type kubeClient struct {
	identity  string
	typed     kubernetes.Interface
	dynamic   dynamic.Interface
	discovery discovery.DiscoveryInterface
	mapper    meta.RESTMapper
	context   string
	cluster   string
	namespace string
}

// kubeconfigPath 归一化配置路径；留空时使用当前用户的 ~/.kube/config。
func kubeconfigPath(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		raw = filepath.Join(home, ".kube", "config")
	}
	if strings.HasPrefix(raw, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		raw = filepath.Join(home, raw[2:])
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("无法读取 kubeconfig: %w", err)
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("kubeconfig 必须是普通文件")
	}
	if info.Size() > 4<<20 {
		return "", errors.New("kubeconfig 超过 4 MB")
	}
	return abs, nil
}

// clusterFor 解析环境实际使用的 kubeconfig 和 context。环境可以只覆盖 context
// 来复用同一份 kubeconfig 中的多个集群，也可以覆盖 kubeconfig 连接完全不同的集群。
func (p Platform) clusterFor(env Environment) (string, string) {
	path, context := strings.TrimSpace(env.Kubeconfig), strings.TrimSpace(env.KubeContext)
	if path == "" {
		path = strings.TrimSpace(p.Kubeconfig)
		if context == "" {
			context = strings.TrimSpace(p.KubeContext)
		}
	}
	return path, context
}

func (p Platform) kubeClient() (*kubeClient, error) {
	return p.kubeClientFor(Environment{})
}

// kubeClientFor 按环境解析的 kubeconfig 路径和 context 建连。证书、token 与 exec
// 插件都由 client-go 的 kubeconfig 解析处理，应用不复制或保存集群凭据。
func (p Platform) kubeClientFor(env Environment) (*kubeClient, error) {
	path, context := p.clusterFor(env)
	path, err := kubeconfigPath(path)
	if err != nil {
		return nil, err
	}
	rules := clientcmd.NewDefaultClientConfigLoadingRules()
	rules.ExplicitPath = path
	overrides := &clientcmd.ConfigOverrides{}
	if context != "" {
		overrides.CurrentContext = context
	}
	loader := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(rules, overrides)
	cfg, err := loader.ClientConfig()
	if err != nil {
		return nil, fmt.Errorf("加载 kubeconfig: %w", err)
	}
	cfg.Timeout = 25 * time.Second
	cfg.QPS, cfg.Burst = 20, 30
	cfg.UserAgent = "devops-agent/0.5"

	raw, err := loader.RawConfig()
	if err != nil {
		return nil, fmt.Errorf("读取 kubeconfig: %w", err)
	}
	contextName := context
	if contextName == "" {
		contextName = raw.CurrentContext
	}
	namespace, _, err := loader.Namespace()
	if err != nil {
		return nil, err
	}
	if len(cfg.CAData) == 0 && cfg.CAFile != "" {
		cfg.CAData, err = os.ReadFile(cfg.CAFile)
		if err != nil {
			return nil, err
		}
		cfg.CAFile = ""
	}
	identity := hashValue([]any{contextName, cfg.Host, namespace, cfg.ServerName, cfg.Insecure, identity.Digest(cfg.CAData)})
	typed, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("创建 Kubernetes 客户端: %w", err)
	}
	dyn, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("创建 Kubernetes 动态客户端: %w", err)
	}
	disc := typed.Discovery()
	mapper := restmapper.NewDeferredDiscoveryRESTMapper(memory.NewMemCacheClient(disc))
	return &kubeClient{typed: typed, dynamic: dyn, discovery: disc, mapper: mapper, context: contextName, cluster: cfg.Host, identity: identity, namespace: namespace}, nil
}

func (e *Engine) TestKube(project string) (KubeInfo, error) {
	p, err := e.Platform(project)
	if err != nil {
		return KubeInfo{}, err
	}
	k, err := p.kubeClient()
	if err != nil {
		return KubeInfo{}, err
	}
	return testKubeConnection(k)
}

// TestKubeConfig 用表单里填写的 kubeconfig/context 直接测试连接，无需先保存平台配置。
func (e *Engine) TestKubeConfig(kubeconfig, contextName string) (KubeInfo, error) {
	p := Platform{Kubeconfig: kubeconfig, KubeContext: contextName}
	k, err := p.kubeClient()
	if err != nil {
		return KubeInfo{}, err
	}
	return testKubeConnection(k)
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
	k, err := p.kubeClientFor(env)
	if err != nil {
		return KubeInfo{}, err
	}
	info, err := testKubeConnection(k)
	info.Environment = name
	return info, err
}

func testKubeConnection(k *kubeClient) (KubeInfo, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	info := KubeInfo{Context: k.context, Cluster: k.cluster, Namespace: k.namespace}
	v, err := k.discovery.ServerVersion()
	if err != nil {
		return info, fmt.Errorf("连接 kube-apiserver: %w", err)
	}
	info.Version = v.GitVersion
	if list, err := k.typed.CoreV1().Namespaces().List(ctx, metav1.ListOptions{Limit: 200}); err == nil {
		for _, n := range list.Items {
			info.Namespaces = append(info.Namespaces, n.Name)
		}
		sort.Strings(info.Namespaces)
	}
	return info, nil
}

// KubeContexts 读取 kubeconfig 中的 context 名称，供界面选择；不发起集群请求。
func KubeContexts(config string) ([]string, error) {
	path, err := kubeconfigPath(config)
	if err != nil {
		return nil, err
	}
	rules := clientcmd.NewDefaultClientConfigLoadingRules()
	rules.ExplicitPath = path
	raw, err := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(rules, &clientcmd.ConfigOverrides{}).RawConfig()
	if err != nil {
		return nil, fmt.Errorf("解析 kubeconfig: %w", err)
	}
	names := make([]string, 0, len(raw.Contexts))
	for name := range raw.Contexts {
		names = append(names, name)
	}
	sort.Strings(names)
	return names, nil
}
