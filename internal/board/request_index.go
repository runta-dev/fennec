package board

import (
	"slices"
	"time"
)

const RequestPageSize = 20

type RequestListRun struct {
	ID       string `json:"id,omitempty"`
	Session  string `json:"session"`
	Location string `json:"location,omitempty"`
	State    string `json:"state,omitempty"`
}

type RequestListSummary struct {
	Summary
	Runs []RequestListRun `json:"runs,omitempty"`
}

type RequestPage struct {
	Items    []RequestListSummary `json:"items"`
	Total    int                  `json:"total"`
	Next     int                  `json:"next,omitempty"`
	Revision string               `json:"revision"`
	At       int64                `json:"at"`
	IDs      []int                `json:"ids,omitempty"`
	Reset    bool                 `json:"reset,omitempty"`
}

func requestListSummary(summary Summary) RequestListSummary {
	request := summary.Request
	summary.Request = Request{
		Number: request.Number, Title: request.Title, Status: request.Status,
		Author: request.Author, Created: request.Created, Updated: request.Updated,
		DoneAt:       request.DoneAt,
		RunningSince: request.RunningSince,
		Agent:        request.Agent, Session: request.Session, RunLocation: request.RunLocation,
		Failure: request.Failure, FailureCode: request.FailureCode, Votes: request.Votes,
	}
	if summary.Latest != nil {
		latest := summary.Latest
		summary.Latest = &Message{Body: latest.Body, Author: latest.Author, At: latest.At}
	}
	row := RequestListSummary{Summary: summary}
	for _, run := range request.Runs {
		if run.Session != "" {
			row.Runs = append(row.Runs, RequestListRun{ID: run.ID, Session: run.Session, Location: run.Location, State: run.State})
		}
	}
	return row
}

func (s Store) RequestIndex(project string, offset int, revision string, since int64) (RequestPage, error) {
	at := time.Now().Add(-time.Second).UnixNano()
	idx, err := s.requestIndexData(project)
	if err != nil {
		return RequestPage{}, err
	}
	list := idx.items
	page := RequestPage{Items: []RequestListSummary{}, Total: len(list), Revision: idx.revision, At: at}
	if offset < 0 || since < 0 {
		return RequestPage{}, ErrInvalid
	}
	if revision != "" && revision != idx.revision {
		return RequestPage{}, ErrConflict
	}
	if since > 0 {
		for i, mtime := range idx.mtimes {
			if mtime >= since {
				page.Items = append(page.Items, cloneRequestListSummary(list[i]))
			}
		}
		if len(page.Items) <= RequestPageSize {
			page.IDs = slices.Clone(idx.ids)
			if page.IDs == nil {
				page.IDs = []int{}
			}
			return page, nil
		}
		page.Reset, page.IDs, offset = true, nil, 0
	}
	offset = min(offset, len(list))
	end := min(offset+RequestPageSize, len(list))
	if end > offset {
		items := make([]RequestListSummary, end-offset)
		for i := offset; i < end; i++ {
			items[i-offset] = cloneRequestListSummary(list[i])
		}
		page.Items = items
	} else {
		page.Items = []RequestListSummary{}
	}
	if end < len(list) {
		page.Next = end
	}
	return page, nil
}
