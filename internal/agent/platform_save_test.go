package agent

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"devops-agent/internal/credential"
)

func TestPlatformDraftRevisionAndTokenRecovery(t *testing.T) {
	e := engine(t)
	if err := e.SaveCI("a", CIDraft{Repository: "team/app", GitHubToken: "key1", CI: CIConfig{Provider: "github", Workflow: "ci.yml"}}); err != nil {
		t.Fatal(err)
	}
	p, err := e.Platform("a")
	if err != nil || p.Revision == "" {
		t.Fatal(err)
	}
	if err = e.SaveDeployment("a", "", "", Environment{}); !errors.Is(err, errPlatformChanged) {
		t.Fatal(err)
	}
	if err = e.SaveObservationDraft("a", ObservabilityInput{}); !errors.Is(err, errPlatformChanged) {
		t.Fatal(err)
	}
	if err = e.SaveCI("a", CIDraft{}); !errors.Is(err, errPlatformChanged) {
		t.Fatal(err)
	}
	if err = e.SaveObservationDraft("a", ObservabilityInput{Revision: p.Revision}); err != nil {
		t.Fatal(err)
	}
	current, err := e.Platform("a")
	if err != nil || current.GitHubToken != "key1" || current.Repository != p.Repository || current.Revision == p.Revision {
		t.Fatal(current, err)
	}
	key := credential.ProjectTokenKey("a", "github")
	for _, revision := range []string{"uncommitted", current.Revision} {
		stage, _ := json.Marshal(stagedCredentials{Project: "a", Revision: revision, Values: map[string]string{key: "key2"}})
		if err = credential.WritePrivateJSON(e.tokensPath(), map[string]string{pendingPlatform: string(stage), key: "key1"}); err != nil {
			t.Fatal(err)
		}
		got, err := e.Platform("a")
		want := "key1"
		if revision == current.Revision {
			want = "key2"
		}
		if err != nil || got.GitHubToken != want {
			t.Fatal(got, err)
		}
		b, err := os.ReadFile(e.tokensPath())
		if err != nil || strings.Contains(string(b), pendingPlatform) {
			t.Fatal("journal still pending", err)
		}
	}
	if _, err = e.db.Exec("CREATE TRIGGER reject_platform BEFORE INSERT ON objects WHEN NEW.kind='platform' BEGIN SELECT RAISE(ABORT,'test'); END"); err != nil {
		t.Fatal(err)
	}
	if err = e.SaveCI("a", CIDraft{Revision: current.Revision, GitHubToken: "rejected"}); err == nil {
		t.Fatal("expected failed write")
	}
	got, err := e.Platform("a")
	if err != nil || got.GitHubToken != "key2" || got.Revision != current.Revision {
		t.Fatal(got, err)
	}
}
