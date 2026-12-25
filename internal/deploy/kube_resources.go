package deploy

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/dynamic"

	"devops-agent/internal/observe"
)

// Check every desired resource, including ConfigMaps and Services. Defaults and
// controller-owned extra fields are allowed; requested values must still match.
func (k *KubeClient) VerifyManifestResources(ctx context.Context, env observe.Environment, plan ManifestPlan) error {
	for _, doc := range plan.Documents {
		obj := doc.Object.DeepCopy()
		mapping, err := k.mapper.RESTMapping(obj.GroupVersionKind().GroupKind(), obj.GroupVersionKind().Version)
		if err != nil {
			return err
		}
		var ri dynamic.ResourceInterface = k.dynamic.Resource(mapping.Resource)
		if mapping.Scope.Name() == meta.RESTScopeNameNamespace {
			ns := obj.GetNamespace()
			if ns == "" {
				ns = env.Namespace
			}
			if ns == "" {
				ns = "default"
			}
			obj.SetNamespace(ns)
			ri = k.dynamic.Resource(mapping.Resource).Namespace(ns)
		}
		actual, err := ri.Get(ctx, obj.GetName(), metav1.GetOptions{})
		if err != nil {
			return fmt.Errorf("核对 %s/%s: %w", obj.GetKind(), obj.GetName(), err)
		}
		if !containsDesired(actual.Object, manifestComparable(obj.Object)) {
			return fmt.Errorf("%s/%s 的实际配置与发布快照不一致", obj.GetKind(), obj.GetName())
		}
	}
	return nil
}

func containsDesired(actual, desired any) bool {
	switch want := desired.(type) {
	case map[string]any:
		got, ok := actual.(map[string]any)
		if !ok {
			return false
		}
		for key, value := range want {
			if !containsDesired(got[key], value) {
				return false
			}
		}
		return true
	case []any:
		got, ok := actual.([]any)
		if !ok {
			return false
		}
		// Named Kubernetes lists may be reordered by the server.
		for i, value := range want {
			if item, ok := value.(map[string]any); ok && item["name"] != nil {
				found := false
				for _, candidate := range got {
					if containsDesired(candidate, value) {
						found = true
						break
					}
				}
				if !found {
					return false
				}
			} else if len(got) != len(want) || !containsDesired(got[i], value) {
				return false
			}
		}
		return true
	default:
		a, _ := json.Marshal(actual)
		b, _ := json.Marshal(desired)
		return string(a) == string(b)
	}
}

// The API writes Secret.stringData into data and never returns stringData.
func manifestComparable(want map[string]any) map[string]any {
	if want["kind"] != "Secret" {
		return want
	}
	if values, ok := want["stringData"].(map[string]any); ok {
		data, _ := want["data"].(map[string]any)
		if data == nil {
			data = map[string]any{}
		}
		for key, value := range values {
			if text, ok := value.(string); ok {
				data[key] = base64.StdEncoding.EncodeToString([]byte(text))
			}
		}
		want["data"] = data
		delete(want, "stringData")
	}
	return want
}
