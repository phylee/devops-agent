package deploy

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"

	"devops-agent/internal/identity"
	"devops-agent/internal/observe"
	"devops-agent/internal/workspace"
)

type manifestDocument struct {
	Object     *unstructured.Unstructured
	Priority   int
	SourceFile string
}

type ManifestPlan struct {
	Files     []ManifestFile
	Documents []manifestDocument
	Workloads []WorkloadRef
	Images    []string
	Hash      string
	Commit    string
	Resources []string
}

type ManifestFile struct {
	Name string
	Data []byte
}

func readManifestFile(root *os.Root, rel string) ([]byte, error) {
	if !workspace.SafePath(rel) {
		return nil, fmt.Errorf("清单路径无效或属于敏感文件: %s", rel)
	}
	ext := strings.ToLower(filepath.Ext(rel))
	if ext != ".yaml" && ext != ".yml" {
		return nil, fmt.Errorf("清单 %s 不是 YAML 文件", rel)
	}
	f, err := workspace.OpenLocalFile(root, rel)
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

func ParseManifestFiles(files []ManifestFile, env observe.Environment, image string) (ManifestPlan, error) {
	plan := ManifestPlan{}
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
		plan.Workloads = append(plan.Workloads, WorkloadRef{Kind: doc.Object.GetKind(), Namespace: ns, Name: doc.Object.GetName(), Container: container})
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
	h := identity.HashValue(map[string]any{"env": hashEnv, "image": image, "files": files})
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
