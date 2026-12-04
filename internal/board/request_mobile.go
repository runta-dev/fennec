package board

import (
	"net/url"
	"sort"
	"strconv"
	"time"
)

const (
	defaultMobileDoneLimit     = 20
	defaultMobileDonePageLimit = 30
	maxMobilePageLimit         = 200
)

// RequestMobilePage is the paginated response for GET /v1/projects/{id}/requests?paged=1.
// On first screen (status empty), Items holds all active threads plus up to done_limit
// most recently updated resolved threads. Older resolved threads are fetched with
// status=resolved&offset=<done_next>&limit=<n>.
type RequestMobilePage struct {
	Items       []Summary `json:"items"`
	DoneTotal   int       `json:"done_total"`
	DoneNext    int       `json:"done_next,omitempty"`
	HasMoreDone bool      `json:"has_more_done,omitempty"`
}

func summaryOrderTime(s Summary) time.Time {
	if !s.Updated.IsZero() {
		return s.Updated
	}
	return s.Created
}

func sortResolvedDesc(list []Summary) {
	sort.SliceStable(list, func(i, j int) bool {
		ti, tj := summaryOrderTime(list[i]), summaryOrderTime(list[j])
		if !ti.Equal(tj) {
			return ti.After(tj)
		}
		return list[i].Number > list[j].Number
	})
}

func parseNonNegativeInt(raw string, fallback int) (int, error) {
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < 0 {
		return 0, ErrInvalid
	}
	return value, nil
}

func paginateMobileRequests(list []Summary, query url.Values) (RequestMobilePage, error) {
	status := query.Get("status")
	switch status {
	case "":
		doneLimit, err := parseNonNegativeInt(query.Get("done_limit"), defaultMobileDoneLimit)
		if err != nil {
			return RequestMobilePage{}, err
		}
		if doneLimit > maxMobilePageLimit {
			doneLimit = maxMobilePageLimit
		}
		active := make([]Summary, 0, len(list))
		resolved := make([]Summary, 0, len(list))
		for _, item := range list {
			if item.Status == Resolved {
				resolved = append(resolved, item)
			} else {
				active = append(active, item)
			}
		}
		sortResolvedDesc(resolved)
		take := min(doneLimit, len(resolved))
		items := make([]Summary, 0, len(active)+take)
		items = append(items, active...)
		items = append(items, resolved[:take]...)
		page := RequestMobilePage{
			Items:     items,
			DoneTotal: len(resolved),
		}
		if take < len(resolved) {
			page.DoneNext = take
			page.HasMoreDone = true
		}
		return page, nil

	case Resolved:
		offset, err := parseNonNegativeInt(query.Get("offset"), 0)
		if err != nil {
			return RequestMobilePage{}, err
		}
		limit, err := parseNonNegativeInt(query.Get("limit"), defaultMobileDonePageLimit)
		if err != nil || limit == 0 {
			return RequestMobilePage{}, ErrInvalid
		}
		if limit > maxMobilePageLimit {
			limit = maxMobilePageLimit
		}
		resolved := make([]Summary, 0, len(list))
		for _, item := range list {
			if item.Status == Resolved {
				resolved = append(resolved, item)
			}
		}
		sortResolvedDesc(resolved)
		start := min(offset, len(resolved))
		end := min(start+limit, len(resolved))
		items := make([]Summary, end-start)
		copy(items, resolved[start:end])
		page := RequestMobilePage{
			Items:     items,
			DoneTotal: len(resolved),
		}
		if end < len(resolved) {
			page.DoneNext = end
			page.HasMoreDone = true
		}
		return page, nil

	default:
		return RequestMobilePage{}, ErrInvalid
	}
}
