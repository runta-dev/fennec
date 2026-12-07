package ingestion

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Command is an ingestion that is an external program, such as a script that
// reads a source over ssh. Each run starts Run; it prints whatever it likes
// and, as its last line, the number of items it fetched, either bare or as
// {"items": N}. Probe, when set, is run under the probe timeout and must exit
// 0. Both run in their own process group, so killing a hung run also kills
// the ssh (or anything else) it started.
type Command struct {
	Def       Spec
	RunArgs   []string // the run command and its arguments
	ProbeArgs []string // the probe command; empty means always reachable
	Dir       string
	Env       []string
	Execute   func(context.Context, []string, string) ([]byte, error)
}

func (c Command) Spec() Spec { return c.Def }

func (c Command) Probe(ctx context.Context) error {
	if len(c.ProbeArgs) == 0 {
		return nil
	}
	out, err := c.exec(ctx, c.ProbeArgs)
	if err != nil {
		return fmt.Errorf("%w%s", err, tail(out))
	}
	return nil
}

func (c Command) Run(ctx context.Context) (Result, error) {
	out, err := c.exec(ctx, c.RunArgs)
	res := Result{Output: lastLines(out, 20)}
	if err != nil {
		return res, fmt.Errorf("%w%s", err, tail(out))
	}
	n, perr := itemsOf(out)
	if perr != nil {
		return res, perr
	}
	res.Items = n
	return res, nil
}

func (c Command) exec(ctx context.Context, argv []string) ([]byte, error) {
	if len(argv) == 0 {
		return nil, errors.New("no command")
	}
	if c.Execute != nil {
		return c.Execute(ctx, argv, c.Dir)
	}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir, cmd.Env = c.Dir, c.Env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// Kill the whole group: a hung script's ssh child holds the pipes open.
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 2 * time.Second
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	err := cmd.Run()
	if ctx.Err() != nil {
		err = fmt.Errorf("killed: %w", ctx.Err())
	}
	return buf.Bytes(), err
}

// itemsOf reads the item count from a run's last non-empty line.
func itemsOf(out []byte) (int, error) {
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	last := strings.TrimSpace(lines[len(lines)-1])
	if n, err := strconv.Atoi(last); err == nil && n >= 0 {
		return n, nil
	}
	var v struct {
		Items *int `json:"items"`
	}
	if json.Unmarshal([]byte(last), &v) == nil && v.Items != nil && *v.Items >= 0 {
		return *v.Items, nil
	}
	return 0, fmt.Errorf("its last line %q is not an item count", trimTo(last, 120))
}

func tail(out []byte) string {
	if t := lastLines(out, 3); t != "" {
		return ": " + t
	}
	return ""
}

func lastLines(out []byte, n int) string {
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return trimTo(strings.Join(lines, "\n"), 4000)
}

func trimTo(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
