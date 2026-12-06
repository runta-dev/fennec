package setup

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"testing"

	"fennec/internal/proptest"
)

// When both computers edited providers.json, each provider ends up as the
// Mac's copy if the Mac changed or added it, the cloud's if only the cloud
// changed it or only the cloud has it, and gone if the Mac removed it.
func TestPropertyProvidersMergeEntryByEntry(t *testing.T) {
	type entry = map[string]any
	canonical := func(v any) string {
		data, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	encode := func(list []entry) string { return canonical(map[string]any{"providers": list}) }
	proptest.Run(t, 40, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		edit := func(e entry) entry {
			return entry{"id": e["id"], "models": []any{proptest.Word(r, 4)}}
		}
		var sent []entry
		for i := 0; i < 1+r.Intn(4); i++ {
			sent = append(sent, entry{"id": fmt.Sprintf("p%d", i), "off": r.Intn(2) == 0})
		}
		if _, err := migrateFixture(home, "providers.json", encode(sent)); err != nil {
			t.Fatal(err)
		}
		want := map[string]entry{}
		cloud, mac := []entry{}, []entry{}
		for _, e := range sent {
			cloudCopy, macCopy := e, e
			if r.Intn(2) == 0 {
				cloudCopy = edit(e)
			}
			cloud = append(cloud, cloudCopy)
			switch r.Intn(3) {
			case 0:
				want[e["id"].(string)] = cloudCopy
				mac = append(mac, macCopy)
			case 1:
				macCopy = edit(e)
				want[e["id"].(string)] = macCopy
				mac = append(mac, macCopy)
			}
		}
		cloud = append(cloud, entry{"id": "cloud-only", "off": true})
		want["cloud-only"] = cloud[len(cloud)-1]
		if r.Intn(2) == 0 {
			added := entry{"id": "mac-only", "models": []any{"m"}}
			mac = append(mac, added)
			want["mac-only"] = added
		}
		path := filepath.Join(home, ".config/magpie/providers.json")
		if err := os.WriteFile(path, []byte(encode(cloud)), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := migrateFixture(home, "providers.json", encode(mac)); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			Providers []entry `json:"providers"`
		}
		if err := json.Unmarshal(data, &doc); err != nil {
			t.Fatal(err)
		}
		got := map[string]entry{}
		for _, e := range doc.Providers {
			got[e["id"].(string)] = e
		}
		if canonical(got) != canonical(want) {
			t.Fatalf("sent %s\ncloud %s\nmac %s\ngot %s\nwant %s", encode(sent), encode(cloud), encode(mac), data, canonical(want))
		}
	})
}
