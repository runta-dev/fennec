package board

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

// The person's time zone (FEN-469). The cloud has no idea where the person
// is, so their clients report the system time zone as an IANA name (the Mac
// daemon, iOS) on every project (Project.TimeZone, replicated like the rest
// of project.json). The owner agent shows times in it, with the offset, and
// writes times for the person in it. Unset or unknown is UTC.

// ValidTimeZone reports whether name is an IANA zone this computer knows.
// "Local" and "" are refused: the name has to mean the same on every computer.
func ValidTimeZone(name string) bool {
	if name == "" || name == "Local" || len(name) > 64 || strings.ContainsAny(name, " \x00\r\n") {
		return false
	}
	_, err := time.LoadLocation(name)
	return err == nil
}

// Zone loads an IANA name; UTC when it is empty or unknown here.
func Zone(name string) *time.Location {
	if name == "" || name == "Local" {
		return time.UTC
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return time.UTC
	}
	return loc
}

// Location is the project's time zone (UTC when none was reported).
func (p Project) Location() *time.Location { return Zone(p.TimeZone) }

// ZoneOffset names t's offset from UTC the way the person reads it: "UTC+8",
// "UTC+5:30", "UTC-3", or "UTC".
func ZoneOffset(t time.Time) string {
	_, secs := t.Zone()
	if secs == 0 {
		return "UTC"
	}
	sign := "+"
	if secs < 0 {
		sign, secs = "-", -secs
	}
	h, m := secs/3600, secs%3600/60
	if m == 0 {
		return fmt.Sprintf("UTC%s%d", sign, h)
	}
	return fmt.Sprintf("UTC%s%d:%02d", sign, h, m)
}

// LocalTime formats t in loc with layout, followed by the offset:
// "2026-12-01 20:34 (UTC+8)".
func LocalTime(t time.Time, loc *time.Location, layout string) string {
	t = t.In(loc)
	return t.Format(layout) + " (" + ZoneOffset(t) + ")"
}

// SetTimeZone records the person's time zone on every project that has
// another one, and returns how many it changed. A client calls it when it
// starts and when its system time zone changes.
func (s Store) SetTimeZone(name string) (int, error) {
	if !ValidTimeZone(name) {
		return 0, ErrInvalid
	}
	unlock, err := s.lock()
	if err != nil {
		return 0, err
	}
	defer unlock()
	projects, err := s.Projects()
	if err != nil {
		return 0, err
	}
	changed := 0
	for _, p := range projects {
		if p.Deleted || p.TimeZone == name {
			continue
		}
		p.TimeZone = name
		if err := s.commit(filepath.Join(s.projectDir(p.ID), "project.json"), p); err != nil {
			return changed, err
		}
		changed++
	}
	return changed, nil
}

// timeZone is the one the board's projects have, for a new project: the
// person's clients report theirs only when it changes.
func (s Store) timeZone() string {
	projects, _ := s.Projects()
	for _, p := range projects {
		if !p.Deleted && p.TimeZone != "" {
			return p.TimeZone
		}
	}
	return ""
}
