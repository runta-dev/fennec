package setup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// FEN-930: the cloud installs exactly desktop/distribution/core-version, and
// that pin cannot move without its release checksums.
func TestHerdrCorePinHasChecksums(t *testing.T) {
	if !regexp.MustCompile(`^\d+\.\d+\.\d+$`).MatchString(HerdrCoreVersion) {
		t.Fatalf("core-version %q is not X.Y.Z", HerdrCoreVersion)
	}
	sums, ok := herdrCoreSums[HerdrCoreVersion]
	hex64 := regexp.MustCompile(`^[0-9a-f]{64}$`)
	if !ok || !hex64.MatchString(sums.X86_64) || !hex64.MatchString(sums.Aarch64) {
		t.Fatalf("no checksums for herdr-core %s: add them from https://releases.herdr.dev/core/%[1]s/manifest.json", HerdrCoreVersion)
	}
	for _, want := range []string{"pinned='" + HerdrCoreVersion + "'", sums.X86_64, sums.Aarch64} {
		if !strings.Contains(HerdrSetupScript, want) {
			t.Fatalf("setup script lacks %q", want)
		}
	}
	if strings.Contains(HerdrSetupScript, "{{") {
		t.Fatal("unfilled placeholder in setup script")
	}
}

// Fennec.app bundles the submodule; it must be the pinned release.
func TestHerdrCorePinMatchesSubmodule(t *testing.T) {
	data, err := os.ReadFile("../../desktop/vendor/herdr-core/crates/herdr-core/Cargo.toml")
	if err != nil {
		t.Skip("herdr-core submodule not checked out")
	}
	match := regexp.MustCompile(`(?m)^version = "([^"]+)"`).FindSubmatch(data)
	if match == nil || string(match[1]) != HerdrCoreVersion {
		t.Fatalf("submodule herdr-core is %q, core-version pins %s: move them together", match, HerdrCoreVersion)
	}
}

// An older core is upgraded in place: verified archive, atomic swap, then
// `server restart` so the holder keeps terminals. Never stop, start or clean
// state under a running core, and a second run changes nothing.
func TestHerdrUpgradesOlderCoreWithoutEndingTerminals(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(home, ".local/bin")
	state := filepath.Join(home, ".local/state/herdr-core/default")
	stub := filepath.Join(home, "stub-bin")
	for _, dir := range []string{bin, state, stub} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	holder := filepath.Join(state, "default.holder.1234.sock")
	os.WriteFile(holder, nil, 0o600)
	os.WriteFile(filepath.Join(home, "running"), []byte("9.9.8"), 0o600)
	fake := func(version string) string {
		return `#!/bin/sh
case "$1 $2" in
 '--version ') echo 'hc ` + version + `';;
 'server status') test "$3" = --json && printf '{"holder":{"current":true},"version":"%s"}\n' "$(cat "$HOME/running")"; exit 0;;
 'server restart') echo ` + version + ` > "$HOME/running"; echo restart >> "$HOME/restarts";;
 'ls --json') exit 0;;
 *) echo "$*" >> "$HOME/forbidden"; exit 97;;
esac
`
	}
	os.WriteFile(filepath.Join(bin, "herdr-core"), []byte(fake("9.9.8")), 0o700)

	var archive bytes.Buffer
	zw := gzip.NewWriter(&archive)
	tw := tar.NewWriter(zw)
	body := []byte(fake("9.9.9"))
	tw.WriteHeader(&tar.Header{Name: "herdr-core", Mode: 0o755, Size: int64(len(body))})
	tw.Write(body)
	tw.Close()
	zw.Close()
	tarball := filepath.Join(home, "core.tar.gz")
	os.WriteFile(tarball, archive.Bytes(), 0o600)
	sum := sha256.Sum256(archive.Bytes())
	herdrCoreSums["9.9.9"] = struct{ X86_64, Aarch64 string }{hex.EncodeToString(sum[:]), hex.EncodeToString(sum[:])}
	t.Cleanup(func() { delete(herdrCoreSums, "9.9.9") })
	os.WriteFile(filepath.Join(stub, "curl"), []byte(`#!/bin/sh
while [ $# -gt 0 ]; do [ "$1" = -o ] && out=$2; shift; done
echo fetch >> "$HOME/fetches"
cp '`+tarball+`' "$out"
`), 0o700)

	for run := 0; run < 2; run++ {
		cmd := exec.Command("sh", "-s")
		cmd.Env = append(os.Environ(), "HOME="+home, "XDG_STATE_HOME="+filepath.Join(home, ".local/state"), "PATH="+stub+":"+os.Getenv("PATH"))
		cmd.Stdin = strings.NewReader(herdrSetupScript("9.9.9"))
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("run %d: %v\n%s", run, err, out)
		}
	}
	if out, _ := exec.Command(filepath.Join(bin, "herdr-core"), "--version").Output(); string(out) != "hc 9.9.9\n" {
		t.Fatalf("installed %q", out)
	}
	for file, want := range map[string]string{"restarts": "restart\n", "fetches": "fetch\n", "running": "9.9.9\n"} {
		if got, _ := os.ReadFile(filepath.Join(home, file)); string(got) != want {
			t.Fatalf("%s = %q, want %q", file, got, want)
		}
	}
	if got, err := os.ReadFile(filepath.Join(home, "forbidden")); err == nil {
		t.Fatalf("touched the running core: %s", got)
	}
	if _, err := os.Stat(holder); err != nil {
		t.Fatal("holder socket removed: terminals would be orphaned")
	}
}
