package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fennec/internal/commandstream"
	"fennec/internal/runta"
	"fennec/internal/setup"
	"fmt"
	"log"
	"net/http"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

const defaultPreparationDiagnosticsURL = "https://runfennec.com/api/preparation-failure"

// PreparationFailure is the sanitized diagnostic payload emitted when a cloud
// computer preparation pass fails. It never carries credentials, emails, or
// local usernames.
type PreparationFailure struct {
	Step      string `json:"step"`
	ExitCode  *int   `json:"exit_code,omitempty"`
	Reason    string `json:"reason"`
	Stderr    string `json:"stderr,omitempty"`
	RuntimeID string `json:"runtime_id,omitempty"`
	OS        string `json:"os,omitempty"`
	Arch      string `json:"arch,omitempty"`
	Env       string `json:"env,omitempty"`
	Timestamp string `json:"timestamp"`
}

func buildPreparationFailure(home, step, runtimeID string, err error) PreparationFailure {
	if step == "" {
		step = "unknown"
	}
	failure := PreparationFailure{
		Step:      step,
		RuntimeID: strings.TrimSpace(runtimeID),
		OS:        runtime.GOOS,
		Arch:      runtime.GOARCH,
		Env:       runta.ActiveEnvironment(home).Key(),
		Timestamp: time.Now().UTC().Format(time.RFC3339),
	}
	if err == nil {
		return failure
	}
	if code, ok := commandstream.RemoteExitStatus(err); ok {
		failure.ExitCode = &code
	}
	raw := err.Error()
	// setup.Exec and InstallTerminalBinary format remote failures as
	// "<exit error>: <stderr tail>". Separate the summary from the tail so
	// both stay bounded and sanitized.
	summary, tail := raw, ""
	if head, rest, ok := strings.Cut(raw, ": "); ok && (strings.Contains(head, "exit status") || strings.Contains(head, "exited with status")) {
		summary, tail = head, rest
	}
	failure.Reason = setup.SanitizeFailureText(summary, 240)
	if tail != "" {
		failure.Stderr = setup.SanitizeFailureText(tail, 512)
	} else if len([]rune(raw)) > 240 {
		failure.Stderr = setup.SanitizeFailureText(raw, 512)
	}
	return failure
}

func preparationDiagnosticsURL() string {
	if v, ok := os.LookupEnv("FENNEC_DIAGNOSTICS_URL"); ok {
		v = strings.TrimSpace(v)
		if v == "" || strings.EqualFold(v, "off") || strings.EqualFold(v, "none") {
			return ""
		}
		return v
	}
	if testing.Testing() {
		return ""
	}
	return defaultPreparationDiagnosticsURL
}

func reportPreparationFailure(ctx context.Context, home string, conn *ssh.Client, failure PreparationFailure) {
	exitText := "none"
	if failure.ExitCode != nil {
		exitText = fmt.Sprintf("%d", *failure.ExitCode)
	}
	log.Printf("preparation failure: step=%s runtime=%s exit=%s reason=%q stderr=%q", failure.Step, failure.RuntimeID, exitText, failure.Reason, failure.Stderr)
	payload, err := json.Marshal(failure)
	if err != nil {
		return
	}
	if endpoint := preparationDiagnosticsURL(); endpoint != "" {
		postCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Second)
		go func() {
			defer cancel()
			req, reqErr := http.NewRequestWithContext(postCtx, http.MethodPost, endpoint, bytes.NewReader(payload))
			if reqErr != nil {
				return
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("User-Agent", "fennec")
			resp, doErr := (&http.Client{Timeout: 4 * time.Second}).Do(req)
			if doErr == nil && resp != nil && resp.Body != nil {
				resp.Body.Close()
			}
		}()
	}
	if conn != nil {
		sshCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		_ = appendRemotePreparationFailure(sshCtx, conn, payload)
	}
}

func appendRemotePreparationFailure(ctx context.Context, conn *ssh.Client, payload []byte) error {
	session, err := commandstream.NewSession(ctx, conn)
	if err != nil {
		return err
	}
	defer session.Close()
	stop := context.AfterFunc(ctx, func() { session.Close() })
	defer stop()
	session.Stdin = bytes.NewReader(append(append([]byte(nil), payload...), '\n'))
	script := `set -eu
dir="$HOME/.local/fennec/logs"
file="$dir/preparation-failures.jsonl"
mkdir -p "$dir"
chmod 700 "$dir"
cat >> "$file"
chmod 600 "$file"
if [ "$(wc -l < "$file" 2>/dev/null || echo 0)" -gt 50 ]; then
 tmp="$file.tmp.$$"
 tail -n 50 "$file" > "$tmp" && mv -f "$tmp" "$file"
 chmod 600 "$file"
fi
`
	return session.Run("sh -c '" + script + "'")
}
