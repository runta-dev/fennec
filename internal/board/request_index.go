package board

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"sort"
	"time"
)

const RequestPageSize = 20

type RequestPage struct {
	Items    []Summary `json:"items"`
	Total    int       `json:"total"`
	Next     int       `json:"next,omitempty"`
	Revision string    `json:"revision"`
	At       int64     `json:"at"`
	IDs      []int     `json:"ids,omitempty"`
	Reset    bool      `json:"reset,omitempty"`
}

func requestListSummary(summary Summary) Summary {
	request := summary.Request
	summary.Request = Request{
		Number: request.Number, Title: request.Title, Status: request.Status,
		Author: request.Author, Created: request.Created, Updated: request.Updated,
		Agent: request.Agent, Session: request.Session, RunLocation: request.RunLocation,
		Failure: request.Failure, Votes: request.Votes,
	}
	if summary.Latest != nil {
		latest := summary.Latest
		summary.Latest = &Message{Body: latest.Body, Author: latest.Author, At: latest.At}
	}
	return summary
}

func (s Store) RequestIndex(project string, offset int, revision string, since int64) (RequestPage, error) {
	at := time.Now().Add(-time.Second).UnixNano()
	list, err := s.Requests(project)
	if err != nil {
		return RequestPage{}, err
	}
	for index := range list {
		list[index] = requestListSummary(list[index])
	}
	group := func(status string) int {
		switch status {
		case NeedsYou:
			return 0
		case Failed:
			return 1
		case Review:
			return 2
		case "unknown":
			return 3
		case Working:
			return 4
		default:
			return 5
		}
	}
	sort.SliceStable(list, func(left, right int) bool {
		if group(list[left].Status) != group(list[right].Status) {
			return group(list[left].Status) < group(list[right].Status)
		}
		return requestBefore(list[left], list[right])
	})
	encoded, err := json.Marshal(list)
	if err != nil {
		return RequestPage{}, err
	}
	digest := sha256.Sum256(encoded)
	current := hex.EncodeToString(digest[:16])
	page := RequestPage{Items: []Summary{}, Total: len(list), Revision: current, At: at}
	if offset < 0 || since < 0 {
		return RequestPage{}, ErrInvalid
	}
	if revision != "" && revision != current {
		return RequestPage{}, ErrConflict
	}
	if since > 0 {
		page.IDs = make([]int, 0, len(list))
		for _, summary := range list {
			page.IDs = append(page.IDs, summary.Number)
			info, statErr := os.Stat(s.requestPath(project, summary.Number))
			if statErr != nil || !info.ModTime().Before(time.Unix(0, since)) {
				page.Items = append(page.Items, summary)
			}
		}
		if len(page.Items) <= RequestPageSize {
			return page, nil
		}
		page.Reset, page.IDs, offset = true, nil, 0
	}
	offset = min(offset, len(list))
	end := min(offset+RequestPageSize, len(list))
	page.Items = list[offset:end]
	if end < len(list) {
		page.Next = end
	}
	return page, nil
}
