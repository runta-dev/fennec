package setup

import (
	"errors"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

func runHerdrSetupForProperty(t *testing.T, home, script string) ([]byte, error) {
	t.Helper()
	cmd := exec.Command("sh", "-s")
	cmd.Env = append(os.Environ(), "HOME="+home, "XDG_STATE_HOME="+filepath.Join(home, ".local/state"))
	cmd.Stdin = strings.NewReader(script)
	return cmd.CombinedOutput()
}

// An installed Core that is not older than the pin is kept as it is, and
// setup succeeds exactly when its version is pinned, reviewed or verified.
func TestPropertyHerdrSetupKeepsCompatibleNewerCore(t *testing.T) {
	reviewed := []string{"0.1.18", "0.1.19", "0.1.20", "0.1.21"}
	proptest.Run(t, 14, func(t *testing.T, r *rand.Rand) {
		pin := r.Intn(len(reviewed))
		pinned := reviewed[pin]
		version := proptest.Pick(r, append(slices.Clone(reviewed[pin:]), fmt.Sprintf("0.1.%d", 22+r.Intn(8)), fmt.Sprintf("0.2.%d", r.Intn(30)), fmt.Sprintf("1.%d.%d", r.Intn(3), r.Intn(30)))...)
		if r.Intn(5) == 0 {
			version += "-dev"
		}
		verified := proptest.Pick(r, "", version, "0.1.29")
		home := t.TempDir()
		bin := filepath.Join(home, ".local/bin")
		if err := os.MkdirAll(bin, 0700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(bin, "herdr-core")
		fake := "#!/bin/sh\ncase \"$1 $2\" in\n '--version ') echo 'hc " + version + "';;\n 'server status') echo '{\"version\":\"" + version + "\"}';;\n 'ls --json') echo '{\"terminals\":[]}';;\n *) echo unexpected-mutation >&2; exit 97;;\nesac\n"
		if err := os.WriteFile(path, []byte(fake), 0700); err != nil {
			t.Fatal(err)
		}
		out, err := runHerdrSetupForProperty(t, home, herdrSetupScriptWithVerifiedVersion(pinned, verified))
		compatible := version == pinned || (verified != "" && version == verified) || slices.Contains(reviewed, version)
		var exit *exec.ExitError
		switch {
		case compatible && err != nil:
			t.Fatalf("pinned %s rejected compatible core %s (verified %q): %v %s", pinned, version, verified, err, out)
		case !compatible && (!errors.As(err, &exit) || exit.ExitCode() != 78 || !strings.Contains(string(out), HerdrUpdateRequiredStatus)):
			t.Fatalf("pinned %s accepted unreviewed core %s (verified %q): %v %s", pinned, version, verified, err, out)
		}
		if after, _ := os.ReadFile(path); string(after) != fake {
			t.Fatalf("core %s was replaced", version)
		}
	})
}

// Whatever socket, pid and lock files a crashed Core left behind, setup of the
// pinned Core clears them, starts it and keeps every other state file.
func TestPropertyHerdrSetupClearsAnyStaleState(t *testing.T) {
	proptest.Run(t, 8, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		bin := filepath.Join(home, ".local/bin")
		state := filepath.Join(home, ".local/state/herdr-core/default")
		for _, dir := range []string{bin, state} {
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
		}
		stale := []string{}
		for _, name := range []string{"default.sock", "core.lock", "core.pid", proptest.Word(r, 8) + ".sock", proptest.Word(r, 8) + ".pid"} {
			if r.Intn(2) == 0 {
				stale = append(stale, name)
			}
		}
		if len(stale) == 0 {
			stale = append(stale, "default.sock")
		}
		kept := proptest.Word(r, 8) + ".json"
		for _, name := range append(stale, kept) {
			if err := os.WriteFile(filepath.Join(state, name), []byte("stale"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		fake := `#!/bin/sh
state="$HOME/.local/state/herdr-core/default"
case "$1 $2" in
 '--version ') echo 'hc ` + HerdrCoreVersion + `';;
 'server status') test -f "$HOME/core-running";;
 'server start')
  for f in "$state"/*.sock "$state"/*.pid "$state/core.lock"; do
   if [ -e "$f" ]; then echo 'address already in use' >&2; exit 1; fi
  done
  touch "$HOME/core-running"
  ;;
 'server stop') rm -f "$HOME/core-running";;
 'ls --json') test -f "$HOME/core-running";;
 *) exit 97;;
esac
`
		if err := os.WriteFile(filepath.Join(bin, "herdr-core"), []byte(fake), 0700); err != nil {
			t.Fatal(err)
		}
		if out, err := runHerdrSetupForProperty(t, home, HerdrSetupScript); err != nil {
			t.Fatalf("stale %v did not self-heal: %v %s", stale, err, out)
		}
		for _, name := range stale {
			if _, err := os.Stat(filepath.Join(state, name)); !os.IsNotExist(err) {
				t.Fatalf("stale %s survived", name)
			}
		}
		if _, err := os.Stat(filepath.Join(state, kept)); err != nil {
			t.Fatalf("unrelated state %s removed: %v", kept, err)
		}
		if _, err := os.Stat(filepath.Join(home, "core-running")); err != nil {
			t.Fatal("core not running")
		}
	})
}
