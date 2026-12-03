package board

import "testing"

func TestSetRoutingUnchanged(t *testing.T) {
	s := Store{Home: t.TempDir(), Role: "local"}
	r := Routing{Device: "1234abcd", Locations: map[string]string{"claude": "cloud", "codex": "local"}}
	if err := s.SetRouting(r); err != nil {
		t.Fatal(err)
	}
	count := func() int {
		out, err := s.Sync(Exchange{})
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, event := range out.Events {
			if event.Object == "routing.json" {
				n++
			}
		}
		return n
	}
	first := count()
	if first == 0 {
		t.Fatal("first SetRouting wrote nothing")
	}
	unlock, err := s.lock()
	if err != nil {
		t.Fatal(err)
	}
	for range 5 {
		if err = s.SetRouting(Routing{Device: "1234abcd", Locations: map[string]string{"codex": "local", "claude": "cloud"}}); err != nil {
			unlock()
			t.Fatal(err)
		}
	}
	unlock()
	if got := count(); got != first {
		t.Fatalf("unchanged SetRouting wrote events: %d then %d", first, got)
	}
	if err = s.SetRouting(Routing{Device: "1234abcd", Locations: map[string]string{"claude": "local", "codex": "local"}}); err != nil {
		t.Fatal(err)
	}
	if got := count(); got != first+1 {
		t.Fatalf("a changed routing should add one event: %d then %d", first, got)
	}
}
