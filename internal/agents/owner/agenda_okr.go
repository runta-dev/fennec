package owner

import (
	"regexp"
	"sort"
	"strings"
	"time"

	"fennec/internal/board"
)

var cycleDates = regexp.MustCompile(`\b(?:\d{4}-)?\d{2}-\d{2}\b`)

func (r Runner) observeKRs(project string, now time.Time) (board.AgendaBook, error) {
	_, body := r.agendaFocus(project)
	objectives, _ := board.AgendaObjectives(strings.Join(agendaOKRLines(body), "\n"))
	return r.Store.ChangeAgenda(project, func(book *board.AgendaBook) error {
		if len(objectives) == 0 {
			return nil
		}
		if book.CycleStarted.IsZero() {
			book.CycleStarted = now
		}
		for _, line := range strings.Split(body, "\n") {
			if !strings.HasPrefix(line, "## OKR") || line == book.CycleHeading {
				continue
			}
			dates := cycleDates.FindAllString(line, -1)
			if len(dates) == 2 {
				start, startErr := parseCycleDate(dates[0], now, r.zone(project))
				end, endErr := parseCycleDate(dates[1], start, r.zone(project))
				if len(dates[1]) == 5 && end.Before(start) {
					end = end.AddDate(1, 0, 0)
				}
				if startErr == nil && endErr == nil && !end.Before(start) {
					book.CycleStarted, book.CycleEnded = start, end.AddDate(0, 0, 1)
					book.CycleHeading = line
				}
			}
		}
		observations := map[string]board.AgendaKRObservation{}
		for _, objective := range objectives {
			for _, result := range objective.Results {
				if result.Done {
					continue
				}
				value := result.Current
				if value == "" {
					value = result.Line
				}
				old, found := book.KRs[result.ID]
				if !found || old.Value != value {
					old = board.AgendaKRObservation{Value: value, Changed: now}
				}
				observations[result.ID] = old
			}
		}
		book.KRs = observations
		return nil
	})
}

func parseCycleDate(value string, reference time.Time, location *time.Location) (time.Time, error) {
	if len(value) == 5 {
		value = reference.In(location).Format("2006") + "-" + value
	}
	return time.ParseInLocation("2006-01-02", value, location)
}

func okrGaps(book board.AgendaBook, now time.Time) []agendaGap {
	var gaps []agendaGap
	end := book.CycleEnded
	if end.IsZero() && !book.CycleStarted.IsZero() {
		end = book.CycleStarted.Add(agendaStale)
	}
	if !end.IsZero() && !now.Before(end) {
		gaps = append(gaps, agendaGap{why: "OKR cycle ended: score every KR from 0 to 1 and propose the next cycle draft (agenda action=cycle)"})
	}
	keys := make([]string, 0, len(book.KRs))
	for key := range book.KRs {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		observation := book.KRs[key]
		if now.Sub(observation.Changed) >= agendaStale {
			gaps = append(gaps, agendaGap{why: key + " unchanged for two weeks; proactively align on an intervention"})
		}
	}
	return gaps
}
