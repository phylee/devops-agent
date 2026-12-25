package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"

	"devops-agent/internal/observe"
	"devops-agent/internal/workspace"
)

// buildManifestPlan 从当前 YAML 构建计划并保留内容快照。Git 提交号仅用于追溯。
func BuildManifestPlan(project string, env observe.Environment, image string) (ManifestPlan, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	commit, _ := workspace.Git(ctx, project, nil, "rev-parse", "HEAD")
	root, err := os.OpenRoot(project)
	if err != nil {
		return ManifestPlan{}, err
	}
	defer root.Close()
	files := make([]ManifestFile, 0, len(env.Manifests))
	for _, rel := range env.Manifests {
		b, err := readManifestFile(root, rel)
		if err != nil {
			return ManifestPlan{}, err
		}
		files = append(files, ManifestFile{Name: rel, Data: b})
	}
	plan, err := ParseManifestFiles(files, env, image)
	if err != nil {
		return plan, err
	}
	plan.Commit = strings.TrimSpace(commit)
	plan.Files = files
	return plan, nil
}

// buildManifestPlanAt 按发布记录中的提交读取清单，用于回退。
func BuildManifestPlanAt(project string, manifests []string, commit string, env observe.Environment, image string) (ManifestPlan, error) {
	if !sha1Commit.MatchString(commit) {
		return ManifestPlan{}, errors.New("发布记录中的提交号无效")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	files := make([]ManifestFile, 0, len(manifests))
	for _, rel := range manifests {
		if !workspace.SafePath(rel) || (strings.ToLower(filepath.Ext(rel)) != ".yaml" && strings.ToLower(filepath.Ext(rel)) != ".yml") {
			return ManifestPlan{}, fmt.Errorf("发布记录中的清单路径无效: %s", rel)
		}
		b, err := workspace.Git(ctx, project, nil, "show", commit+":"+rel)
		if err != nil {
			return ManifestPlan{}, fmt.Errorf("读取提交 %s 中的清单 %s: %w", commit[:8], rel, err)
		}
		files = append(files, ManifestFile{Name: rel, Data: []byte(b)})
	}
	plan, err := ParseManifestFiles(files, env, image)
	if err != nil {
		return plan, err
	}
	plan.Commit = commit
	return plan, nil
}

func (k *KubeClient) ApplyManifestPlan(ctx context.Context, env observe.Environment, plan ManifestPlan, dryRun bool) error {
	return k.ApplyManifestPlanTracked(ctx, env, plan, dryRun, nil)
}

func (k *KubeClient) ApplyManifestPlanTracked(ctx context.Context, env observe.Environment, plan ManifestPlan, dryRun bool, record func(int, string, error) error) error {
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
