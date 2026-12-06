package cli

import (
	"context"
	"fmt"
	"net/http/httptrace"
	"strings"
	"sync"
	"time"
)

// boardTiming records where one board request spent its time, so a board
// sync timeout says which step stalled (FEN-1049): waiting for the cloud
// channel, getting the resident transport (reused or reconnected), opening
// the board socket on it, writing the request, waiting for the first response
// byte, and reading the response. Only durations and error classes are kept,
// never request or response content.
type boardTiming struct {
	mu        sync.Mutex
	start     time.Time
	marks     [boardPhaseCount]time.Time
	writeErr  error
	wroteDone bool
}

const (
	boardPhaseChannel = iota
	boardPhaseTransport
	boardPhaseSocket
	boardPhaseWrite
	boardPhaseFirstByte
	boardPhaseRead
	boardPhaseCount
)

var boardPhaseNames = [boardPhaseCount]string{"channel_wait", "transport", "socket_open", "write", "first_byte", "read"}

type boardTimingKey struct{}

func withBoardTiming(ctx context.Context, timing *boardTiming) context.Context {
	timing.start = time.Now()
	ctx = context.WithValue(ctx, boardTimingKey{}, timing)
	return httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		WroteRequest: func(info httptrace.WroteRequestInfo) {
			timing.mu.Lock()
			timing.writeErr, timing.wroteDone = info.Err, true
			timing.mu.Unlock()
			if info.Err == nil {
				timing.mark(boardPhaseWrite)
			}
		},
		GotFirstResponseByte: func() { timing.mark(boardPhaseFirstByte) },
	})
}

// boardTimingFrom is nil unless the caller asked for timing; mark is nil-safe.
func boardTimingFrom(ctx context.Context) *boardTiming {
	timing, _ := ctx.Value(boardTimingKey{}).(*boardTiming)
	return timing
}

func (t *boardTiming) mark(phase int) {
	if t == nil {
		return
	}
	t.mu.Lock()
	if t.marks[phase].IsZero() {
		t.marks[phase] = time.Now()
	}
	t.mu.Unlock()
}

// String is one log fragment: each phase's own duration, "-" for a phase
// never reached, and stalled_in naming the first unfinished one.
func (t *boardTiming) String() string {
	now := time.Now()
	t.mu.Lock()
	defer t.mu.Unlock()
	var fields []string
	stalled := "none"
	previous := t.start
	for phase, at := range t.marks {
		if at.IsZero() {
			if stalled == "none" {
				stalled = boardPhaseNames[phase]
				// The stalled phase ran until now.
				fields = append(fields, fmt.Sprintf("%s=%s+", boardPhaseNames[phase], now.Sub(previous).Round(time.Millisecond)))
			} else {
				fields = append(fields, boardPhaseNames[phase]+"=-")
			}
			continue
		}
		fields = append(fields, fmt.Sprintf("%s=%s", boardPhaseNames[phase], at.Sub(previous).Round(time.Millisecond)))
		previous = at
	}
	write := "none"
	if t.wroteDone {
		write = "ok"
		if t.writeErr != nil {
			write = "error"
		}
	}
	return fmt.Sprintf("total=%s stalled_in=%s %s write_result=%s",
		now.Sub(t.start).Round(time.Millisecond), stalled, strings.Join(fields, " "), write)
}
