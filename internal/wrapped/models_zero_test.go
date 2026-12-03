package wrapped

import "testing"

func TestAgentModelsFoldsBeforeRounding(t *testing.T) {
	for _, tiny := range []int{1, 3} {
		stats := Stats{Models: &ModelStats{CountedPer: "turn", ByModel: map[string]int{
			"main": 10000 - 2*tiny, "tiny-a": tiny, "tiny-b": tiny,
		}}}
		row, _, ok := agentModels("pi", stats)
		if !ok || row.Split[0].Model != "main" {
			t.Fatalf("missing main model: %+v", row)
		}
		for _, share := range row.Split {
			if share.Percent <= 0 || share.Model == "tiny-a" || share.Model == "tiny-b" {
				t.Fatalf("zero or tiny named row: %+v", row)
			}
		}
		if tiny == 1 && len(row.Split) != 1 {
			t.Fatalf("rounded-zero Others visible: %+v", row)
		}
		if tiny == 3 && (len(row.Split) != 2 || row.Split[1] != (ModelShare{"others", "Others", 0.1})) {
			t.Fatalf("tiny shares must accumulate before rounding: %+v", row)
		}
	}
}
