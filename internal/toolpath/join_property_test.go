package toolpath

import (
	"math/rand"
	"slices"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// For any inherited PATH, Join puts Fennec's directories first, keeps every
// inherited entry in its order ahead of the toolchains it did not already
// list, always includes the Go and Rust toolchains, and never adds an empty
// or repeated entry.
func TestPropertyJoinKeepsToolchainsWithoutShadowing(t *testing.T) {
	proptest.Run(t, 500, func(t *testing.T, r *rand.Rand) {
		home := "/home/" + proptest.Word(r, 8)
		pool := append([]string{"/usr/bin", "/bin", "/usr/local/sbin", "", "/opt/" + proptest.Word(r, 5)}, append(FennecDirs(home), ToolchainDirs(home)...)...)
		var inherited []string
		for range r.Intn(8) {
			inherited = append(inherited, proptest.Pick(r, pool...))
		}
		current := strings.Join(inherited, ":")
		got := strings.Split(Join(home, current), ":")
		fennec, toolchains := FennecDirs(home), ToolchainDirs(home)
		if !slices.Equal(got[:len(fennec)], fennec) {
			t.Fatalf("Join(%q) = %q does not start with Fennec's directories", current, got)
		}
		seen := map[string]bool{}
		for _, dir := range got {
			if dir == "" || seen[dir] {
				t.Fatalf("Join(%q) = %q has an empty or repeated entry %q", current, got, dir)
			}
			seen[dir] = true
		}
		for _, dir := range toolchains {
			if !seen[dir] {
				t.Fatalf("Join(%q) = %q misses toolchain %s", current, got, dir)
			}
		}
		var kept []string
		for _, dir := range got {
			if slices.Contains(inherited, dir) && !slices.Contains(fennec, dir) {
				kept = append(kept, dir)
			}
		}
		var want []string
		for _, dir := range inherited {
			if dir != "" && !slices.Contains(fennec, dir) && !slices.Contains(want, dir) {
				want = append(want, dir)
			}
		}
		if !slices.Equal(kept, want) {
			t.Fatalf("Join(%q) = %q reorders inherited entries: %q, want %q", current, got, kept, want)
		}
		last := -1
		for i, dir := range got {
			if slices.Contains(want, dir) {
				last = i
			}
		}
		for _, dir := range toolchains {
			if !slices.Contains(inherited, dir) && slices.Index(got, dir) < last {
				t.Fatalf("Join(%q) = %q puts toolchain %s ahead of inherited entries", current, got, dir)
			}
		}
		if again := Join(home, strings.Join(got, ":")); again != strings.Join(got, ":") {
			t.Fatalf("Join is not idempotent: %q then %q", got, again)
		}
	})
}
