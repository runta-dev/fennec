package threadscheduler

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// FEN-656: serve ensured the scheduler once, before the deploy switched the
// link, and never again, leaving fennec-threads.service on the old binary.
func TestServiceKeeperFollowsBinaryLink(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(home, ".local/fennec/bin")
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(bin, "fennec-terminal")
	point := func(version string) string {
		target := filepath.Join(home, ".local/fennec/terminal", version, "fennec-terminal")
		if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, nil, 0700); err != nil {
			t.Fatal(err)
		}
		os.Remove(link)
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		return target
	}
	var ensured []string
	var fail error
	keeper := ServiceKeeper{ensure: func(_ context.Context, home string) error {
		if fail != nil {
			return fail
		}
		binary, err := filepath.EvalSymlinks(filepath.Join(home, ".local/fennec/bin/fennec-terminal"))
		ensured = append(ensured, binary)
		return err
	}}
	ensure := func() error { return keeper.Ensure(context.Background(), home) }

	old := point("old")
	if err := ensure(); err != nil {
		t.Fatal(err)
	}
	if err := ensure(); err != nil {
		t.Fatal(err)
	}
	if len(ensured) != 1 || ensured[0] != old {
		t.Fatalf("unchanged link re-ensured: %v", ensured)
	}
	// The deploy switches the link after serve already ensured the old binary.
	updated := point("new")
	if err := ensure(); err != nil {
		t.Fatal(err)
	}
	if len(ensured) != 2 || ensured[1] != updated {
		t.Fatalf("scheduler stayed on the old binary: %v", ensured)
	}
	// A failure is retried on the next connection instead of being cached.
	point("newer")
	fail = errors.New("systemctl failed")
	if err := ensure(); err == nil {
		t.Fatal("failure was hidden")
	}
	fail = nil
	if err := ensure(); err != nil || len(ensured) != 3 {
		t.Fatalf("failure was cached: %v %v", err, ensured)
	}
}
