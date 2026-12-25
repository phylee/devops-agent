package pipeline

import (
	"testing"

	"devops-agent/internal/ci"
)

func TestProviderValidationWithoutDispatch(t *testing.T) {
	client := ci.Client{CI: ci.CIConfig{Provider: "jenkins"}}
	d := PipelineDefinition{Kind: "jenkins"}
	if _, err := d.provider(client).Trigger("", nil); err == nil || err.Error() != "请输入分支名" {
		t.Fatalf("expected empty branch rejection, got %v", err)
	}
	d = PipelineDefinition{Kind: "http", HTTP: PipelineConfig{WebhookOnly: true, TriggerURL: "https://example.invalid/build"}}
	if _, err := d.provider(client).Test(); err != nil {
		t.Fatalf("webhook-only check should stay offline: %v", err)
	}
}
