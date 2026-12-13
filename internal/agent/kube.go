package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/discovery/cached/memory"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/restmapper"
	"k8s.io/client-go/tools/clientcmd"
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
	identity := hashValue([]any{contextName, cfg.Host, namespace, cfg.ServerName, cfg.Insecure, digest(cfg.CAData)})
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

func (k *kubeClient) workload(ctx context.Context, env Environment) (WorkloadStatus, error) {
	return k.workloadRef(ctx, workloadRef{Kind: env.WorkloadKind, Namespace: env.Namespace, Name: env.Workload}, env.Container)
}

func (k *kubeClient) workloadRef(ctx context.Context, ref workloadRef, container string) (WorkloadStatus, error) {
	w := WorkloadStatus{Kind: ref.Kind, Namespace: ref.Namespace, Name: ref.Name, Container: container}
	switch ref.Kind {
	case "Deployment":
		d, err := k.typed.AppsV1().Deployments(ref.Namespace).Get(ctx, ref.Name, metav1.GetOptions{})
		if err != nil {
			return w, fmt.Errorf("读取 Deployment %s/%s: %w", ref.Namespace, ref.Name, err)
		}
		if w.Image, err = containerImage(d.Spec.Template.Spec.Containers, container); err != nil {
			return w, err
		}
		desired := int32(1)
		if d.Spec.Replicas != nil {
			desired = *d.Spec.Replicas
		}
		w.Generation, w.ObservedGeneration = d.Generation, d.Status.ObservedGeneration
		w.Desired, w.Updated, w.Ready = desired, d.Status.UpdatedReplicas, d.Status.ReadyReplicas
		w.Available, w.Unavailable = d.Status.AvailableReplicas, d.Status.UnavailableReplicas
		w.Complete = w.ObservedGeneration >= w.Generation && w.Updated == desired && d.Status.Replicas == desired && w.Available >= desired && w.Unavailable == 0
		for _, c := range d.Status.Conditions {
			if c.Type == appsv1.DeploymentProgressing && c.Status == corev1.ConditionFalse {
				w.Failed = true
				w.Message = c.Message
			}
		}
		if d.Spec.Selector != nil {
			sel, err := metav1.LabelSelectorAsSelector(d.Spec.Selector)
			if err == nil {
				w.Pods, _ = k.pods(ctx, ref.Namespace, sel.String(), container)
			}
		}
	case "StatefulSet":
		s, err := k.typed.AppsV1().StatefulSets(ref.Namespace).Get(ctx, ref.Name, metav1.GetOptions{})
		if err != nil {
			return w, fmt.Errorf("读取 StatefulSet %s/%s: %w", ref.Namespace, ref.Name, err)
		}
		if w.Image, err = containerImage(s.Spec.Template.Spec.Containers, container); err != nil {
			return w, err
		}
		desired := int32(1)
		if s.Spec.Replicas != nil {
			desired = *s.Spec.Replicas
		}
		w.Generation, w.ObservedGeneration = s.Generation, s.Status.ObservedGeneration
		w.Desired, w.Updated, w.Ready = desired, s.Status.UpdatedReplicas, s.Status.ReadyReplicas
		w.Available = s.Status.ReadyReplicas
		w.Complete = w.ObservedGeneration >= w.Generation && w.Updated == desired && w.Ready >= desired && s.Status.CurrentRevision == s.Status.UpdateRevision
		if s.Spec.Selector != nil {
			sel, err := metav1.LabelSelectorAsSelector(s.Spec.Selector)
			if err == nil {
				w.Pods, _ = k.pods(ctx, ref.Namespace, sel.String(), container)
			}
		}
	default:
		return w, fmt.Errorf("不支持的工作负载类型 %q", ref.Kind)
	}
	w.Digest = imageDigest(w.Image)
	if w.Digest == "" {
		for _, pod := range w.Pods {
			if pod.Digest != "" && (pod.Image == "" || sameImage(pod.Image, w.Image)) {
				w.Digest = pod.Digest
				break
			}
		}
	}
	if len(w.Pods) > 20 {
		w.Pods = w.Pods[:20]
	}
	return w, nil
}

// workloadStatuses 读取一组工作负载的当前状态，顺序与 refs 一致。
func (k *kubeClient) workloadStatuses(ctx context.Context, refs []workloadRef) []WorkloadStatus {
	out := make([]WorkloadStatus, 0, len(refs))
	for _, ref := range refs {
		st, err := k.workloadRef(ctx, ref, ref.Container)
		if err != nil {
			st.Message = err.Error()
			st.Failed = !apierrors.IsNotFound(err)
		}
		out = append(out, st)
	}

	return out
}

func containerImage(containers []corev1.Container, name string) (string, error) {
	if name == "" && len(containers) > 0 {
		return containers[0].Image, nil
	}
	for _, c := range containers {
		if c.Name == name {
			return c.Image, nil
		}
	}
	if name == "" {
		return "", errors.New("工作负载没有容器")
	}
	return "", fmt.Errorf("工作负载中没有名为 %q 的容器", name)
}

func (k *kubeClient) pods(ctx context.Context, namespace, selector, container string) ([]PodStatus, error) {
	list, err := k.typed.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: selector, Limit: 200})
	if err != nil {
		return nil, err
	}
	out := make([]PodStatus, 0, len(list.Items))
	for _, pod := range list.Items {
		p := PodStatus{Name: pod.Name, Phase: string(pod.Status.Phase)}
		for _, c := range pod.Spec.Containers {
			if c.Name == container {
				p.Image = c.Image
				break
			}
		}
		for _, c := range pod.Status.ContainerStatuses {
			if c.Name != container {
				continue
			}
			if c.State.Waiting != nil {
				p.Waiting = c.State.Waiting.Reason
				p.Message = c.State.Waiting.Message
			}
			if c.State.Terminated != nil && c.State.Terminated.Reason != "Completed" {
				p.Waiting = c.State.Terminated.Reason
				p.Message = c.State.Terminated.Message
			}
			if d := imageDigest(c.ImageID); d != "" {
				p.Digest = d
			}
		}
		out = append(out, p)
	}
	return out, nil
}

// setImage 通过 strategic merge patch 更新指定容器镜像。Patch 只包含容器名，
// 避免覆盖工作负载上其他由他人管理的字段。
func (k *kubeClient) setImage(ctx context.Context, env Environment, image, release string) error {
	patch := map[string]any{
		"spec": map[string]any{
			"template": map[string]any{
				"metadata": map[string]any{"annotations": map[string]string{
					"kubernetes.io/change-cause": "devops-agent " + release,
					"devops-agent/release":       release,
				}},
				"spec": map[string]any{"containers": []map[string]string{{"name": env.Container, "image": image}}},
			},
		},
	}
	b, err := json.Marshal(patch)
	if err != nil {
		return err
	}
	opts := metav1.PatchOptions{FieldManager: "devops-agent"}
	switch env.WorkloadKind {
	case "Deployment":
		_, err = k.typed.AppsV1().Deployments(env.Namespace).Patch(ctx, env.Workload, types.StrategicMergePatchType, b, opts)
	case "StatefulSet":
		_, err = k.typed.AppsV1().StatefulSets(env.Namespace).Patch(ctx, env.Workload, types.StrategicMergePatchType, b, opts)
	default:
		return fmt.Errorf("不支持的工作负载类型 %q", env.WorkloadKind)
	}
	if err != nil {
		return fmt.Errorf("更新 %s/%s 镜像: %w", env.Namespace, env.Workload, err)
	}
	return nil
}

type manifestDocument struct {
	Object     *unstructured.Unstructured
	Priority   int
	SourceFile string
}

type manifestPlan struct {
	Files     []manifestFile
	Documents []manifestDocument
	Workloads []workloadRef
	Images    []string
	Hash      string
	Commit    string
	Resources []string
}

type manifestFile struct {
	Name string
	Data []byte
}

func readManifestFile(root *os.Root, rel string) ([]byte, error) {
	if !safePath(rel) {
		return nil, fmt.Errorf("清单路径无效或属于敏感文件: %s", rel)
	}
	ext := strings.ToLower(filepath.Ext(rel))
	if ext != ".yaml" && ext != ".yml" {
		return nil, fmt.Errorf("清单 %s 不是 YAML 文件", rel)
	}
	f, err := openLocalFile(root, rel)
	if err != nil {
		return nil, fmt.Errorf("读取清单 %s: %w", rel, err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("清单 %s 必须是普通文件", rel)
	}
	b, err := io.ReadAll(io.LimitReader(f, 512<<10+1))
	if err != nil {
		return nil, err
	}
	if len(b) > 512<<10 {
		return nil, fmt.Errorf("清单 %s 超过 512 KB", rel)
	}
	return b, nil
}

func parseManifestFiles(files []manifestFile, env Environment, image string) (manifestPlan, error) {
	plan := manifestPlan{}
	replaced := 0
	inject := image != ""
	explicit := inject && env.Container != ""
	for _, file := range files {
		dec := utilyaml.NewYAMLOrJSONDecoder(bytes.NewReader(file.Data), 4096)
		for {
			var raw map[string]any
			err := dec.Decode(&raw)
			if err == io.EOF {
				break
			}
			if err != nil {
				return plan, fmt.Errorf("解析清单 %s: %w", file.Name, err)
			}
			if len(raw) == 0 {
				continue
			}
			objs, err := expandManifest(raw)
			if err != nil {
				return plan, fmt.Errorf("%s: %w", file.Name, err)
			}
			for _, obj := range objs {
				if obj.Object.GetAPIVersion() == "" || obj.Object.GetKind() == "" {
					return plan, fmt.Errorf("%s: 清单缺少 apiVersion 或 kind", file.Name)
				}
				obj.SourceFile = file.Name
				obj.Priority = manifestPriority(obj.Object.GetKind())
				if inject {
					if explicit {
						if _, err := setManifestImages(obj.Object.Object, env.Container, image); err != nil {
							return plan, fmt.Errorf("%s: %w", file.Name, err)
						}
					} else {
						container := env.ImageContainer
						if container == "" {
							containers, _, _ := unstructured.NestedSlice(obj.Object.Object, "spec", "template", "spec", "containers")
							if len(containers) > 1 {
								return plan, errors.New("多容器清单需要指定镜像替换容器名")
							}
							if len(containers) == 1 {
								if c, ok := containers[0].(map[string]any); ok {
									container, _ = c["name"].(string)
								}
							}
						}
						if container != "" {
							n, err := setManifestImages(obj.Object.Object, container, image)
							if err != nil {
								return plan, err
							}
							replaced += n
						}
					}
				}
				plan.Documents = append(plan.Documents, obj)
			}
		}
	}
	if inject && !explicit && replaced == 0 {
		return plan, errors.New("清单中没有匹配的镜像替换容器")
	}
	if len(plan.Documents) == 0 {
		return plan, errors.New("清单中没有可应用的资源")
	}
	// 收集工作负载及其声明镜像（未注入时即 YAML 里写死的镜像）。
	for _, doc := range plan.Documents {
		if !workloadKind(doc.Object.GetKind()) {
			continue
		}
		ns := doc.Object.GetNamespace()
		if ns == "" {
			ns = env.Namespace
		}
		if ns == "" {
			ns = "default"
		}
		if doc.Object.GetKind() != "Deployment" && doc.Object.GetKind() != "StatefulSet" {
			return plan, fmt.Errorf("暂不支持 %s 的部署状态核对", doc.Object.GetKind())
		}
		container := env.ImageContainer
		declared := workloadPrimaryImage(doc.Object)
		if container != "" {
			list, _, _ := unstructured.NestedSlice(doc.Object.Object, "spec", "template", "spec", "containers")
			found := false
			for _, raw := range list {
				if c, ok := raw.(map[string]any); ok && c["name"] == container {
					declared, _ = c["image"].(string)
					found = true
				}
			}
			if !found {
				container = ""
			}
		}
		plan.Workloads = append(plan.Workloads, workloadRef{Kind: doc.Object.GetKind(), Namespace: ns, Name: doc.Object.GetName(), Container: container})
		plan.Images = append(plan.Images, declared)
	}
	if len(plan.Workloads) == 0 {
		return plan, errors.New("清单中没有 Deployment/StatefulSet 等工作负载")
	}
	// 显式容器注入仍校验目标工作负载与容器，避免“看起来发布了、实际没换镜像”。
	if explicit {
		found := 0
		for _, doc := range plan.Documents {
			if objHasImage(doc.Object, env.Container, image) {
				found++
			}
		}
		if found == 0 {
			return plan, fmt.Errorf("清单中没有找到容器 %q", env.Container)
		}
		target := false
		for _, doc := range plan.Documents {
			if doc.Object.GetKind() != env.WorkloadKind || doc.Object.GetName() != env.Workload {
				continue
			}
			target = true
			if !objHasImage(doc.Object, env.Container, image) {
				return plan, fmt.Errorf("清单中的 %s/%s 没有容器 %q", env.WorkloadKind, env.Workload, env.Container)
			}
		}
		if !target {
			return plan, fmt.Errorf("清单中没有配置的工作负载 %s/%s", env.WorkloadKind, env.Workload)
		}
	}
	sort.SliceStable(plan.Documents, func(i, j int) bool {
		a, b := plan.Documents[i], plan.Documents[j]
		if a.Priority != b.Priority {
			return a.Priority < b.Priority
		}
		if a.Object.GetKind() != b.Object.GetKind() {
			return a.Object.GetKind() < b.Object.GetKind()
		}
		return a.Object.GetName() < b.Object.GetName()
	})
	for _, doc := range plan.Documents {
		plan.Resources = append(plan.Resources, doc.Object.GetKind()+"/"+doc.Object.GetName())
	}
	hashEnv := env
	hashEnv.Images = nil // Editing the image picker must not invalidate historical manifests.
	h := hashValue(map[string]any{"env": hashEnv, "image": image, "files": files})
	plan.Hash = h
	return plan, nil
}

func expandManifest(raw map[string]any) ([]manifestDocument, error) {
	obj := &unstructured.Unstructured{Object: raw}
	kind := obj.GetKind()
	if obj.GetName() == "" && !strings.HasSuffix(kind, "List") {
		return nil, errors.New("清单缺少 metadata.name")
	}
	if strings.HasSuffix(kind, "List") {
		items, found, err := unstructured.NestedSlice(raw, "items")
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, fmt.Errorf("%s 缺少 items", kind)
		}
		out := make([]manifestDocument, 0, len(items))
		for _, item := range items {
			m, ok := item.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("%s 的 items 格式无效", kind)
			}
			sub, err := expandManifest(m)
			if err != nil {
				return nil, err
			}
			out = append(out, sub...)
		}
		return out, nil
	}
	return []manifestDocument{{Object: obj}}, nil
}

var containerPaths = [][]string{
	{"spec", "template", "spec", "containers"},
	{"spec", "template", "spec", "initContainers"},
	{"spec", "jobTemplate", "spec", "template", "spec", "containers"},
	{"spec", "jobTemplate", "spec", "template", "spec", "initContainers"},
	{"spec", "containers"},
	{"spec", "initContainers"},
}

func setManifestImages(raw map[string]any, container, image string) (int, error) {
	n := 0
	for _, path := range containerPaths {
		list, found, err := unstructured.NestedSlice(raw, path...)
		if err != nil || !found {
			continue
		}
		for i, item := range list {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if name, _ := m["name"].(string); name != container {
				continue
			}
			m["image"] = image
			list[i] = m
			n++
		}
		if n > 0 {
			if err := unstructured.SetNestedSlice(raw, list, path...); err != nil {
				return n, err
			}
		}
	}
	return n, nil
}

// setAllImages 把清单中所有容器（含 initContainers、CronJob jobTemplate）的镜像替换为目标。
func setAllImages(raw map[string]any, image string) {
	for _, path := range containerPaths {
		list, found, _ := unstructured.NestedSlice(raw, path...)
		if !found {
			continue
		}
		for i, item := range list {
			if m, ok := item.(map[string]any); ok {
				m["image"] = image
				list[i] = m
			}
		}
		_ = unstructured.SetNestedSlice(raw, list, path...)
	}
}

func workloadKind(kind string) bool {
	switch kind {
	case "Deployment", "StatefulSet", "DaemonSet", "ReplicaSet", "Job", "CronJob", "Pod":
		return true
	}
	return false
}

// workloadPrimaryImage 返回工作负载主容器声明的镜像，用于版本对比与记录。
func workloadPrimaryImage(obj *unstructured.Unstructured) string {
	for _, path := range containerPaths {
		list, found, _ := unstructured.NestedSlice(obj.Object, path...)
		if !found || len(list) == 0 {
			continue
		}
		if m, ok := list[0].(map[string]any); ok {
			if img, _ := m["image"].(string); img != "" {
				return img
			}
		}
	}
	return ""
}

func objHasImage(obj *unstructured.Unstructured, container, image string) bool {
	clone := obj.DeepCopy()
	if _, err := setManifestImages(clone.Object, container, image); err != nil {
		return false
	}
	for _, path := range containerPaths {
		list, found, _ := unstructured.NestedSlice(clone.Object, path...)
		if !found {
			continue
		}
		for _, item := range list {
			if m, ok := item.(map[string]any); ok {
				if name, _ := m["name"].(string); name == container {
					return true
				}
			}
		}
	}
	return false
}

func manifestPriority(kind string) int {
	switch kind {
	case "Namespace":
		return 0
	case "CustomResourceDefinition":
		return 1
	case "ServiceAccount", "ClusterRole", "Role":
		return 2
	case "ClusterRoleBinding", "RoleBinding":
		return 3
	case "ConfigMap", "Secret":
		return 4
	case "Service":
		return 5
	case "Deployment", "StatefulSet", "DaemonSet", "ReplicaSet", "Job", "CronJob", "Pod":
		return 6
	case "Ingress", "NetworkPolicy", "HorizontalPodAutoscaler", "PodDisruptionBudget":
		return 7
	default:
		return 8
	}
}

// buildManifestPlan 从当前 YAML 构建计划并保留内容快照。Git 提交号仅用于追溯。
func buildManifestPlan(project string, env Environment, image string) (manifestPlan, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	commit, _ := git(ctx, project, nil, "rev-parse", "HEAD")
	root, err := os.OpenRoot(project)
	if err != nil {
		return manifestPlan{}, err
	}
	defer root.Close()
	files := make([]manifestFile, 0, len(env.Manifests))
	for _, rel := range env.Manifests {
		b, err := readManifestFile(root, rel)
		if err != nil {
			return manifestPlan{}, err
		}
		files = append(files, manifestFile{Name: rel, Data: b})
	}
	plan, err := parseManifestFiles(files, env, image)
	if err != nil {
		return plan, err
	}
	plan.Commit = strings.TrimSpace(commit)
	plan.Files = files
	return plan, nil
}

// buildManifestPlanAt 按发布记录中的提交读取清单，用于回退。
func buildManifestPlanAt(project string, manifests []string, commit string, env Environment, image string) (manifestPlan, error) {
	if !sha1Commit.MatchString(commit) {
		return manifestPlan{}, errors.New("发布记录中的提交号无效")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	files := make([]manifestFile, 0, len(manifests))
	for _, rel := range manifests {
		if !safePath(rel) || (strings.ToLower(filepath.Ext(rel)) != ".yaml" && strings.ToLower(filepath.Ext(rel)) != ".yml") {
			return manifestPlan{}, fmt.Errorf("发布记录中的清单路径无效: %s", rel)
		}
		b, err := git(ctx, project, nil, "show", commit+":"+rel)
		if err != nil {
			return manifestPlan{}, fmt.Errorf("读取提交 %s 中的清单 %s: %w", commit[:8], rel, err)
		}
		files = append(files, manifestFile{Name: rel, Data: []byte(b)})
	}
	plan, err := parseManifestFiles(files, env, image)
	if err != nil {
		return plan, err
	}
	plan.Commit = commit
	return plan, nil
}

func (k *kubeClient) applyManifestPlan(ctx context.Context, env Environment, plan manifestPlan, dryRun bool) error {
	return k.applyManifestPlanTracked(ctx, env, plan, dryRun, nil)
}

func (k *kubeClient) applyManifestPlanTracked(ctx context.Context, env Environment, plan manifestPlan, dryRun bool, record func(int, string, error) error) error {
	opts := metav1.PatchOptions{FieldManager: "devops-agent"}
	if dryRun {
		opts.DryRun = []string{metav1.DryRunAll}
	}
	createdNamespaces := map[string]bool{}
	for _, doc := range plan.Documents {
		if doc.Object.GetKind() == "Namespace" {
			createdNamespaces[doc.Object.GetName()] = true
		}
	}
	for index, doc := range plan.Documents {
		obj := doc.Object
		mapping, err := k.mapper.RESTMapping(obj.GroupVersionKind().GroupKind(), obj.GroupVersionKind().Version)
		if err != nil {
			return fmt.Errorf("解析资源 %s/%s: %w", obj.GetKind(), obj.GetName(), err)
		}
		if mapping.Scope.Name() == meta.RESTScopeNameNamespace {
			ns := obj.GetNamespace()
			if ns == "" {
				ns = env.Namespace
			}
			if ns == "" {
				ns = "default"
			}
			obj.SetNamespace(ns)
			// 预检时新 Namespace 尚未落库，跳过其下资源的 dry-run，执行时按 Kind 顺序先建 Namespace。
			if dryRun && createdNamespaces[ns] && obj.GetKind() != "Namespace" {
				continue
			}
		} else {
			obj.SetNamespace("")
		}
		if obj.GetName() == "" {
			return fmt.Errorf("%s 缺少 metadata.name", obj.GetKind())
		}
		b, err := json.Marshal(obj.Object)
		if err != nil {
			return err
		}
		var ri dynamic.ResourceInterface = k.dynamic.Resource(mapping.Resource)
		if mapping.Scope.Name() == meta.RESTScopeNameNamespace {
			ri = k.dynamic.Resource(mapping.Resource).Namespace(obj.GetNamespace())
		}
		if record != nil {
			if err := record(index, "执行中", nil); err != nil {
				return err
			}
		}
		_, patchErr := ri.Patch(ctx, obj.GetName(), types.ApplyPatchType, b, opts)
		if record != nil {
			state := "已应用"
			if patchErr != nil {
				state = "结果未知"
			}
			if err := record(index, state, patchErr); err != nil {
				return err
			}
		}
		if err := patchErr; err != nil {
			verb := "应用"
			if dryRun {
				verb = "预检"
			}
			return fmt.Errorf("%s %s/%s 失败: %w", verb, obj.GetKind(), obj.GetName(), err)
		}
	}
	return nil
}

func boolPtr(v bool) *bool { return &v }

var (
	sha1Commit    = regexp.MustCompile(`^[a-f0-9]{40}$`)
	imageDigestRE = regexp.MustCompile(`sha256:[a-f0-9]{64}`)
	imageTargetRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]*@sha256:[a-f0-9]{64}$`)
	labelNameRE   = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)
	subdomainName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$`)
)

func imageDigest(image string) string {
	return imageDigestRE.FindString(image)
}

func sameImage(a, b string) bool {
	da, db := imageDigest(a), imageDigest(b)
	if da != "" && db != "" {
		return da == db
	}
	return strings.TrimSpace(a) != "" && strings.TrimSpace(a) == strings.TrimSpace(b)
}

func validateTargetImage(image string) error {
	if !imageTargetRE.MatchString(image) {
		return errors.New("目标镜像必须是完整引用并带不可变摘要，例如 registry.example.com/app@sha256:…")
	}
	if strings.Contains(image, "//") || strings.Contains(image, "..") {
		return errors.New("目标镜像引用无效")
	}
	return nil
}
