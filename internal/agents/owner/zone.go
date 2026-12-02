package owner

import (
	"fennec/internal/board"
	"fmt"
	"time"
	// The cloud computer may lack /usr/share/zoneinfo; the person's zone
	// has to load all the same (FEN-469).
	_ "time/tzdata"
)

// The owner agent reads and writes times in the person's time zone, which
// their clients report on the project (FEN-469, board/timezone.go). Times
// carry the offset ("2026-12-01 20:34 (UTC+8)"), dates don't.

func zoneOf(s Board, project string) *time.Location {
	if s == nil {
		return time.UTC
	}
	p, err := s.Project(project)
	if err != nil {
		return time.UTC
	}
	return p.Location()
}

// zone is the project's time zone.
func (r Runner) zone(project string) *time.Location { return zoneOf(r.Store, project) }

// zone is the project's time zone.
func (t Tools) zone() *time.Location { return zoneOf(t.Store, t.Project) }

// stamp is a time with its offset: layout "2006-01-02 15:04" gives
// "2026-12-01 20:34 (UTC+8)".
func stamp(t time.Time, loc *time.Location, layout string) string {
	return board.LocalTime(t, loc, layout)
}

func completionText(at time.Time, loc *time.Location) string {
	if at.IsZero() {
		return "Done at: unavailable (no recorded completion time)"
	}
	return "Done at: " + stamp(at, loc, "2006-01-02 15:04:05")
}

// day is a date in the person's time zone.
func day(t time.Time, loc *time.Location, layout string) string { return t.In(loc).Format(layout) }

// zoneGuide tells the owner agent which zone the times are in, and to write
// times for the person in it.
func zoneGuide(loc *time.Location, now time.Time) string {
	if loc == time.UTC {
		return ""
	}
	return fmt.Sprintf("\n\nTime: the person's time zone is %s (%s). Every time in your prompt and in your tools' answers is already in it, with its offset. When you write a time for the person, in a post or a thread, write it in their time (e.g. 20:34, or 12-01 20:34), never in UTC.", loc, board.ZoneOffset(now.In(loc)))
}
