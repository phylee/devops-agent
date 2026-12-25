package deploy

import (
	"testing"
)

func TestDesiredResourceComparison(t *testing.T) {
	desired := map[string]any{"spec": map[string]any{"containers": []any{map[string]any{"name": "app", "image": "v1"}}}}
	actual := map[string]any{"spec": map[string]any{"containers": []any{map[string]any{"name": "sidecar", "image": "extra"}, map[string]any{"name": "app", "image": "v1", "imagePullPolicy": "Always"}}}, "status": map[string]any{"ready": true}}
	if !containsDesired(actual, desired) {
		t.Fatal("server default fields and injected named items rejected")
	}
	actual["spec"].(map[string]any)["containers"].([]any)[1].(map[string]any)["image"] = "v2"
	if containsDesired(actual, desired) {
		t.Fatal("wrong requested image accepted")
	}
}

func TestSecretVerificationUsesStoredData(t *testing.T) {
	desired := map[string]any{"kind": "Secret", "stringData": map[string]any{"password": "example"}}
	actual := map[string]any{"kind": "Secret", "data": map[string]any{"password": "ZXhhbXBsZQ=="}}
	if !containsDesired(actual, manifestComparable(desired)) {
		t.Fatal("stringData incorrectly reported as drift")
	}
}
