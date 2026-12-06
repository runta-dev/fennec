package cli

import (
	"context"
	"strings"
	"testing"
)

func TestBoardTimingNamesStalledPhase(t *testing.T) {
	timing := &boardTiming{}
	ctx := withBoardTiming(context.Background(), timing)
	from := boardTimingFrom(ctx)
	from.mark(boardPhaseChannel)
	from.mark(boardPhaseTransport)
	from.mark(boardPhaseSocket)
	from.mark(boardPhaseWrite)
	line := timing.String()
	for _, want := range []string{"stalled_in=first_byte", "channel_wait=", "first_byte=", "read=-"} {
		if !strings.Contains(line, want) {
			t.Errorf("line %q lacks %q", line, want)
		}
	}
	var none *boardTiming
	none.mark(boardPhaseRead) // callers without timing pass nil
}
