package sessionid

import "testing"

// INV-I1 (docs/invariants/README.md): every generated id is valid, and a
// memorable id is a valid one.
func TestRandomIDsAreValid(t *testing.T) {
	for i := 0; i < 1000; i++ {
		id, err := Random()
		if err != nil {
			t.Fatal(err)
		}
		if !Valid(id) {
			t.Fatalf("INV-I1: Random() returned invalid id %q", id)
		}
	}
}

func FuzzMemorableImpliesValid(f *testing.F) {
	for _, id := range []string{"amber-cedar-falcon", "aaa-bbb", "0123456789abcdef0123456789abcdef", "Amber-cedar", "amber-cedar/", "amber\u2011cedar"} {
		f.Add(id)
	}
	f.Fuzz(func(t *testing.T, id string) {
		if Memorable(id) && !Valid(id) {
			t.Fatalf("INV-I1: %q is memorable but not valid", id)
		}
	})
}
