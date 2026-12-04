package runtime

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeAttachCore installs a herdr-core whose Nth `attach` prints the Nth
// script line's output and exits 0, the way Herdr ends an attachment.
func fakeAttachCore(t *testing.T, outputs ...string) (home, calls string) {
	t.Helper()
	home = t.TempDir()
	bin := filepath.Join(home, ".local/bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	calls = filepath.Join(home, "calls")
	script := "#!/bin/sh\necho x >> " + calls + "\nn=$(wc -l < " + calls + ")\ncase $n in\n"
	for i, out := range outputs {
		script += " " + string(rune('1'+i)) + ") printf '" + out + "';;\n"
	}
	script += "esac\n"
	if err := os.WriteFile(filepath.Join(bin, "herdr-core"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return home, calls
}

func liveTerminal(context.Context, ...string) ([]byte, error) {
	return []byte(`{"address":"t1","state":"live","labels":{"fennec.session":"amber-cedar"}}`), nil
}

// FEN-930: an hc upgrade restarts the core under open attachments. Herdr's
// holder keeps the terminal, so the view attaches again instead of ending.
func TestAttachSurvivesCoreRestart(t *testing.T) {
	home, calls := fakeAttachCore(t,
		`before\r\n[lost the core; it keeps t1 running: hc attach t1]\r\n`,
		`after\r\n[detached from t1]\r\n`,
	)
	runtime := &LocalRuntime{Home: home, Run: liveTerminal}
	var out bytes.Buffer
	code, err := runtime.Attach(context.Background(), "t1", "amber-cedar", strings.NewReader(""), &out, &bytes.Buffer{})
	if err != nil || code != 0 {
		t.Fatalf("code %d err %v", code, err)
	}
	data, _ := os.ReadFile(calls)
	if n := strings.Count(string(data), "x"); n != 2 {
		t.Fatalf("attached %d times, want 2", n)
	}
	if got := out.String(); !strings.Contains(got, "before") || !strings.Contains(got, "after") || strings.Contains(got, "lost the core") || !strings.Contains(got, "Session detached.") {
		t.Fatalf("output %q", got)
	}
}

func TestAttachGivesUpWhenTheCoreDoesNotReturn(t *testing.T) {
	coreReturnWait, coreReturnPoll = 50*time.Millisecond, 10*time.Millisecond
	t.Cleanup(func() { coreReturnWait, coreReturnPoll = 20*time.Second, 250*time.Millisecond })
	home, calls := fakeAttachCore(t, `\r\n[lost the core; it keeps t1 running: hc attach t1]\r\n`)
	first := true
	down := errors.New("core unavailable")
	runtime := &LocalRuntime{Home: home, Run: func(ctx context.Context, args ...string) ([]byte, error) {
		if first {
			first = false
			return liveTerminal(ctx, args...)
		}
		return nil, down
	}}
	_, err := runtime.Attach(context.Background(), "t1", "amber-cedar", strings.NewReader(""), &bytes.Buffer{}, &bytes.Buffer{})
	if !errors.Is(err, down) {
		t.Fatalf("err %v", err)
	}
	data, _ := os.ReadFile(calls)
	if n := strings.Count(string(data), "x"); n != 1 {
		t.Fatalf("attached %d times, want 1", n)
	}
}

func TestLostCoreTrailerAcrossEverySplit(t *testing.T) {
	input := "\x1b[0m\r\n[lost the core; it keeps t3x running: hc attach t3x]\r\n"
	for split := 0; split <= len(input); split++ {
		var out strings.Builder
		w := detachOutput{output: &out, address: "t3x", id: "amber-cedar"}
		w.Write([]byte(input[:split]))
		w.Write([]byte(input[split:]))
		w.Flush()
		if out.String() != "\x1b[0m" || !w.lost {
			t.Fatalf("split %d: %q lost=%v", split, out.String(), w.lost)
		}
	}
	var out strings.Builder
	w := detachOutput{output: &out, address: "t3x", id: "amber-cedar"}
	other := "\r\n[lost the core; it keeps t4 running: hc attach t4]\r\n"
	w.Write([]byte(other))
	w.Flush()
	if out.String() != other || w.lost {
		t.Fatalf("another terminal's trailer was taken: %q", out.String())
	}
}
