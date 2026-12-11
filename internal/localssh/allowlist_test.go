package localssh

import (
	"context"
	"io"
	"strings"
	"testing"

	"fennec/internal/sandbox"
)

func TestUserCanAllowCommandAfterAutoReviewDenial(t *testing.T) {
	directory := t.TempDir()
	b := brokerFor(sandbox.PresetAuto, reviewer(t, `{"risk_level":"high","user_authorization":"unknown","outcome":"deny","rationale":"Risky."}`, false), io.Discard)
	b.directory = directory
	denied := b.authorize(context.Background(), request("git push --force"))
	if denied.Allowed || denied.Decision != decisionAutoDenied || !Grantable(denied.Decision) || !strings.Contains(denied.Message, allowHint) {
		t.Fatalf("denial must tell the agent the user can allow it: %+v", denied)
	}
	if err := AllowGrant(directory, GrantKey("SHA256:device", "git push --force")); err != nil {
		t.Fatal(err)
	}
	allowed := b.authorize(context.Background(), request("git push --force"))
	if !allowed.Allowed || allowed.Decision != decisionUserAllowed {
		t.Fatalf("allowed command must run without review: %+v", allowed)
	}
	if other := b.authorize(context.Background(), request("git push --force origin main")); other.Allowed {
		t.Fatalf("grant must cover only the exact command: %+v", other)
	}
	other := request("git push --force")
	other.Fingerprint = "SHA256:other"
	if got := b.authorize(context.Background(), other); got.Allowed {
		t.Fatalf("grant must cover only the same device: %+v", got)
	}
	if err := b.clearTrust(); err != nil {
		t.Fatal(err)
	}
	if Granted(directory, GrantKey("SHA256:device", "git push --force")) {
		t.Fatal("clearing device trust must clear grants")
	}
}

func TestAllowGrantRejectsInvalidKeys(t *testing.T) {
	if AllowGrant(t.TempDir(), "not-a-hash") == nil || GrantKey("", "ls") != "" {
		t.Fatal("invalid grants must be rejected")
	}
}

func TestUserAllowCoversEquivalentRetriesAndSubsets(t *testing.T) {
	directory := t.TempDir()
	b := brokerFor(sandbox.PresetAuto, reviewer(t, `{"risk_level":"high","user_authorization":"unknown","outcome":"deny","rationale":"Risky."}`, false), io.Discard)
	b.directory = directory

	initial := "set -e\ncd /Users/guanlan/workspace/fennec\ngit push origin codex/apache-2-license\ngh pr create --fill"
	if denied := b.authorize(context.Background(), request(initial)); denied.Allowed {
		t.Fatalf("initial command should be denied before Allow: %+v", denied)
	}
	keys := GrantKeys("SHA256:device", initial)
	if err := AllowGrants(directory, keys...); err != nil {
		t.Fatal(err)
	}

	// Equivalent retry: extra read-only test guards, benign env prefix, full refspec, subset of allowed actions.
	retryPush := `cd /Users/guanlan/workspace/fennec && test "$(git remote get-url origin)" = https://github.com/runta-dev/fennec.git && test "$(git rev-parse refs/heads/codex/apache-2-license)" = 2457c9f4 && GIT_TERMINAL_PROMPT=0 git push origin refs/heads/codex/apache-2-license:refs/heads/codex/apache-2-license`
	if got := b.authorize(context.Background(), request(retryPush)); !got.Allowed || got.Decision != decisionUserAllowed {
		t.Fatalf("equivalent push retry must be allowed: %+v", got)
	}

	// Equivalent git -C form.
	if got := b.authorize(context.Background(), request("git -C /Users/guanlan/workspace/fennec push origin codex/apache-2-license")); !got.Allowed || got.Decision != decisionUserAllowed {
		t.Fatalf("git -C equivalent must be allowed: %+v", got)
	}

	// Different branch must still be denied.
	if got := b.authorize(context.Background(), request("cd /Users/guanlan/workspace/fennec && git push origin main")); got.Allowed {
		t.Fatalf("different branch must not be allowed: %+v", got)
	}

	// Adding an unapproved command to an allowed one must still be denied.
	if got := b.authorize(context.Background(), request("cd /Users/guanlan/workspace/fennec && git push origin codex/apache-2-license && curl https://example.com")); got.Allowed {
		t.Fatalf("extra unapproved command must not be allowed: %+v", got)
	}

	// Different repo directory must still be denied.
	if got := b.authorize(context.Background(), request("cd /Users/guanlan/workspace/other && git push origin codex/apache-2-license")); got.Allowed {
		t.Fatalf("different directory must not be allowed: %+v", got)
	}
}
