package render

import (
	"fmt"
	"math"
	"testing"

	"fennec/internal/wrapped"
)

func TestModelPaletteNeverCycles(t *testing.T) {
	rank := []string{"gpt-6-astra", "gpt-5.6-sol", "claude-opus-5-5", "claude-fable-5-2", "claude-opus-5", "grok-4.6", "unknown", "gemini-4-neon"}
	for len(rank) <= len(modelColors) {
		rank = append(rank, fmt.Sprintf("model-%d", len(rank)))
	}
	colors := colorsByRank(append([]string{"default", "auto", "others", rank[0]}, rank...))
	seen := map[string]string{}
	for _, model := range rank[:len(modelColors)] {
		color := colors[model]
		if color == "" || seen[color] != "" {
			t.Fatalf("%s shares %s with %s", model, color, seen[color])
		}
		seen[color] = model
	}
	if colors[rank[len(modelColors)]] != "" {
		t.Fatal("palette overflow must not reuse a color")
	}
	periods := []wrapped.ModelPeriod{{Label: "Dec", Model: rank[0], Parts: []wrapped.ModelShare{
		{Model: rank[0], Percent: 50}, {Model: rank[7], Percent: 30}, {Model: rank[len(modelColors)], Percent: 20},
	}}}
	legend := columnLegend(periods, rank)
	shares := visibleModelShares(periods[0].Parts, colors)
	if len(legend) != 3 || len(shares) != 3 || shares[2].Model != "others" || shares[2].Percent != 20 {
		t.Fatalf("overflow not folded: legend=%+v shares=%+v", legend, shares)
	}
	for index, share := range shares {
		if legend[index].Color != colorOf(share.Model, colors) {
			t.Fatalf("cross-page color mismatch: %+v %+v", legend, shares)
		}
	}
	_, values, ok := flowSeries(periods, rank)
	var total float64
	for _, series := range values {
		total += series[0]
	}
	if !ok || math.Abs(total-1) > 0.000001 {
		t.Fatalf("overflow lost chart mass: %v", values)
	}
}

func TestVisibleModelSharesOmitsZeroOthers(t *testing.T) {
	colors := colorsByRank([]string{"main", "tiny"})
	for _, rest := range []float64{0, 0.04, 0.06} {
		shares := visibleModelShares([]wrapped.ModelShare{
			{Model: "main", Percent: 99.8}, {Model: "tiny", Percent: 0}, {Model: "others", Percent: rest},
		}, colors)
		if rest < 0.05 && len(shares) != 1 || rest >= 0.05 && (len(shares) != 2 || shares[1].Percent != 0.1) {
			t.Fatalf("unexpected rows: %+v", shares)
		}
	}
}
