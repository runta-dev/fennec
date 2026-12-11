package cli

import (
	"context"
	"encoding/json"
	"testing"

	"fennec/internal/audit"
	"fennec/internal/localssh"
)

func TestAllowAuditGrantsExactAndEquivalentRetries(t *testing.T) {
	home := t.TempDir()
	store := audit.NewStore(home)
	fingerprint := "SHA256:cloud-device"
	initial := "set -e\ncd /Users/guanlan/workspace/fennec\ngit push origin codex/apache-2-license\ngh pr create --fill"
	if err := store.Record(audit.Entry{
		ID:        "denied-1",
		Kind:      "exec",
		Command:   initial,
		Reason:    "User approved pushing codex/apache-2-license and creating a PR.",
		Decision:  "auto_review_denied",
		Blocked:   true,
		Grant:     localssh.GrantKey(fingerprint, initial),
		GrantKeys: localssh.GrantKeys(fingerprint, initial),
	}); err != nil {
		t.Fatal(err)
	}

	handler := allowAudit(home, store)
	raw, _ := json.Marshal(map[string]string{"id": "denied-1", "filter": "all"})
	res, err := handler(context.Background(), raw)
	if err != nil {
		t.Fatalf("allowAudit failed: %v", err)
	}
	queried, ok := res.(audit.QueryResult)
	if !ok || len(queried.Entries) != 1 || !queried.Entries[0].Allowed {
		t.Fatalf("expected allowed entry after allowAudit, got %+v", res)
	}

	retryPush := `cd /Users/guanlan/workspace/fennec && test "$(git remote get-url origin)" = https://github.com/runta-dev/fennec.git && GIT_TERMINAL_PROMPT=0 git push origin refs/heads/codex/apache-2-license:refs/heads/codex/apache-2-license`
	if !localssh.GrantedCommand(connectorDirectory(home), fingerprint, retryPush) {
		t.Fatal("equivalent retry push must be granted after Activity Allow")
	}
	if localssh.GrantedCommand(connectorDirectory(home), fingerprint, "cd /Users/guanlan/workspace/fennec && git push origin main") {
		t.Fatal("unrelated branch push must remain ungranted")
	}
}
