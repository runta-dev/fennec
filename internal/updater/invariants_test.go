package updater

import "testing"

// INV-V1 (docs/invariants/README.md): Newer is a strict partial order on
// versions, so an update never cycles: irreflexive, asymmetric, transitive.
func FuzzNewerIsStrictOrder(f *testing.F) {
	versions := []string{"1.0.0", "v1.0.0", "1.0.0-rc.1", "1.0.0-rc.2", "1.0.0-rc.10", "1.0.0-alpha", "1.0.0-1", "1.0.0-rc.01", "1.0.1", "0.9.99", "2.0.0+build", "1.0.0-alpha.beta", "1.0.0-alpha.1"}
	for i := range versions {
		f.Add(versions[i], versions[(i+1)%len(versions)], versions[(i+5)%len(versions)])
	}
	f.Fuzz(func(t *testing.T, a, b, c string) {
		if Newer(a, a) {
			t.Fatalf("INV-V1: %q is newer than itself", a)
		}
		if Newer(a, b) && Newer(b, a) {
			t.Fatalf("INV-V1: %q and %q are each newer than the other", a, b)
		}
		if Newer(a, b) && Newer(b, c) && !Newer(a, c) {
			t.Fatalf("INV-V1: %q > %q > %q but not %q > %q", a, b, c, a, c)
		}
	})
}
