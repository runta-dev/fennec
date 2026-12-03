package render

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
)

func TestCaveatWoffShaAndOFL(t *testing.T) {
	b, err := assets.ReadFile("assets/fonts/Caveat-500-Latin.woff")
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(b)
	if got := hex.EncodeToString(sum[:]); got != "89e60662272f3f03715b918f54389de014c9b7bb6398d3440d5ddb236426b4e8" {
		t.Fatalf("sha256=%s", got)
	}
	ofl, err := assets.ReadFile("assets/fonts/Caveat-OFL.txt")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(ofl), "SIL Open Font License") {
		t.Fatal("OFL missing SIL mention")
	}
}
