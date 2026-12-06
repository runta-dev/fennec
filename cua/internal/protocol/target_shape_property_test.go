package protocol

import (
	"encoding/json"
	"math/rand"
	"strconv"
	"strings"
	"testing"
	"testing/quick"
)

func propertyWrongShape(r *rand.Rand, depth int) string {
	switch r.Intn(5) {
	case 0:
		return strconv.FormatFloat((r.Float64()-0.5)*1e6, 'g', -1, 64)
	case 1:
		return strconv.Itoa(r.Intn(1000))
	case 2:
		return strconv.FormatBool(r.Intn(2) == 0)
	default:
		if depth > 2 {
			return "[]"
		}
		parts := make([]string, r.Intn(4))
		for i := range parts {
			parts[i] = propertyWrongShape(r, depth+1)
			if r.Intn(3) == 0 {
				parts[i] = strconv.Quote(strings.Repeat("e", 1+r.Intn(50)))
			}
		}
		return "[" + strings.Join(parts, ",") + "]"
	}
}

// Any JSON value for a target other than a string or an object is refused
// with an error that says what a target is, clipped, never Go's decoding error.
func TestPropertyTargetWrongShapeSaysWhatATargetIs(t *testing.T) {
	check := func(seed int64, field bool) bool {
		r := rand.New(rand.NewSource(seed))
		value := propertyWrongShape(r, 0)
		var err error
		if field {
			var e Expect
			err = json.Unmarshal([]byte(`{"reads": `+value+`}`), &e)
		} else {
			var target Target
			err = json.Unmarshal([]byte(" "+value+"\n"), &target)
		}
		if err == nil {
			t.Logf("target %s accepted", value)
			return false
		}
		message := err.Error()
		if !strings.Contains(message, "a target is a ref") || strings.Contains(message, "plain") || strings.Contains(message, "Go value") || len(message) > 400 {
			t.Logf("target %s: %v", value, err)
			return false
		}
		return true
	}
	if err := quick.Check(check, &quick.Config{MaxCount: 300, Rand: rand.New(rand.NewSource(1))}); err != nil {
		t.Fatal(err)
	}
}
