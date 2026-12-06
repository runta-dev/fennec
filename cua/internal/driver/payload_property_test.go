package driver

import (
	"encoding/json"
	"math/rand"
	"reflect"
	"testing"
	"testing/quick"
)

type propertyPayloadFields struct {
	Effect         string   `json:"effect,omitempty"`
	DeliveredChars int      `json:"delivered_chars,omitempty"`
	Focused        bool     `json:"focused,omitempty"`
	PID            int      `json:"pid,omitempty"`
	Elements       []string `json:"elements,omitempty"`
}

// A reader of Payload sees the driver's result fields the same whether the
// reply carries them flat or MCP-style in structuredContent.
func TestPropertyPayloadReadsStructuredContent(t *testing.T) {
	effects := []string{"confirmed", "partial", "unconfirmed", "refused", ""}
	check := func(seed int64) bool {
		r := rand.New(rand.NewSource(seed))
		want := propertyPayloadFields{
			Effect:         effects[r.Intn(len(effects))],
			DeliveredChars: r.Intn(200),
			Focused:        r.Intn(2) == 0,
			PID:            r.Intn(90000),
		}
		for i := r.Intn(4); i > 0; i-- {
			want.Elements = append(want.Elements, "s1:"+string(rune('a'+r.Intn(26))))
		}
		flat, _ := json.Marshal(want)
		wrapped, _ := json.Marshal(map[string]any{
			"content":           []map[string]string{{"type": "text", "text": "ok"}},
			"isError":           r.Intn(4) == 0,
			"structuredContent": json.RawMessage(flat),
		})
		nullWrapped, _ := json.Marshal(map[string]any{"content": []any{}, "structuredContent": nil})
		for _, raw := range []json.RawMessage{flat, wrapped} {
			var got propertyPayloadFields
			if err := json.Unmarshal(Payload(raw), &got); err != nil || !reflect.DeepEqual(got, want) {
				t.Logf("reply %s read as %+v (%v), want %+v", raw, got, err, want)
				return false
			}
		}
		if string(Payload(flat)) != string(flat) || string(Payload(nullWrapped)) != string(nullWrapped) {
			t.Logf("a reply without structuredContent changed: %s, %s", Payload(flat), Payload(nullWrapped))
			return false
		}
		return true
	}
	if err := quick.Check(check, &quick.Config{MaxCount: 300, Rand: rand.New(rand.NewSource(1))}); err != nil {
		t.Fatal(err)
	}
}
