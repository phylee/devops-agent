package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"devops-agent/internal/observe"
)

func (k *KubeClient) Workload(ctx context.Context, env observe.Environment) (WorkloadStatus, error) {
	return k.workloadRef(ctx, WorkloadRef{Kind: env.WorkloadKind, Namespace: env.Namespace, Name: env.Workload}, env.Container)
}

func (k *KubeClient) workloadRef(ctx context.Context, ref WorkloadRef, container string) (WorkloadStatus, error) {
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
	w.Digest = ImageDigest(w.Image)
	if w.Digest == "" {
		for _, pod := range w.Pods {
			if pod.Digest != "" && (pod.Image == "" || SameImage(pod.Image, w.Image)) {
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
func (k *KubeClient) WorkloadStatuses(ctx context.Context, refs []WorkloadRef) []WorkloadStatus {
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

func (k *KubeClient) pods(ctx context.Context, namespace, selector, container string) ([]PodStatus, error) {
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
			if d := ImageDigest(c.ImageID); d != "" {
				p.Digest = d
			}
		}
		out = append(out, p)
	}
	return out, nil
}

// setImage 通过 strategic merge patch 更新指定容器镜像。Patch 只包含容器名，
// 避免覆盖工作负载上其他由他人管理的字段。
func (k *KubeClient) SetImage(ctx context.Context, env observe.Environment, image, release string) error {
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
