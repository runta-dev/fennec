package board

import (
	"crypto/sha256"
	"fmt"
)

type BatchAcceptance struct {
	BuildID   string             `json:"build_id"`
	SourceSHA string             `json:"source_sha"`
	Session   string             `json:"session"`
	Status    string             `json:"status"`
	Body      string             `json:"body"`
	Previews  []PreviewReference `json:"previews,omitempty"`
}

func (s Store) AcceptBatchThread(project string, number int, result BatchAcceptance, closePassed bool) (Request, error) {
	unlock, err := s.lock()
	if err != nil {
		return Request{}, err
	}
	defer unlock()
	request, err := s.Request(project, number)
	if err != nil {
		return request, err
	}
	if result.BuildID == "" || len(result.SourceSHA) != 40 || !validText(result.Body, maxBody) {
		return request, ErrInvalid
	}
	switch result.Status {
	case "passed", "failed", "human_review", "blocked":
	default:
		return request, ErrInvalid
	}
	if _, err := previewAttachments(result.Previews); err != nil {
		return request, err
	}
	identity := fmt.Sprintf("batch-%x", sha256.Sum256([]byte(result.BuildID+"/"+result.SourceSHA+"/"+result.Session+"/"+result.Status)))
	alreadyRecorded := false
	for _, message := range request.Messages {
		if message.UID == identity {
			alreadyRecorded = true
			if result.Status != "passed" || !closePassed || request.Status != Review {
				return request, nil
			}
		}
	}
	if request.Session != result.Session || request.Status != Review || request.HasPendingFollowUp() {
		return request, ErrConflict
	}
	if len(request.Messages) >= 2000 {
		return request, ErrInvalid
	}
	now := s.now()
	nextID := 1
	if len(request.Messages) > 0 {
		nextID = request.Messages[len(request.Messages)-1].ID + 1
	}
	if !alreadyRecorded {
		request.Messages = append(request.Messages, Message{UID: identity, ID: nextID, Author: "Batch acceptance", Body: result.Body, Previews: result.Previews, At: now})
	}
	request.Updated = now
	if result.Status == "failed" {
		projectRecord, err := s.Project(project)
		if err != nil {
			return request, err
		}
		return s.commitBegun(projectRecord, request)
	}
	if result.Status == "passed" && closePassed {
		if FeedbackMissing(request) != "" {
			return request, ErrFeedbackPending
		}
		request.Status, request.Reclaim, request.DoneAt = Resolved, true, &now
		request.Closed = &Closure{By: "Batch acceptance", Run: result.Session, Reason: "Installed batch acceptance passed: " + result.BuildID, At: now}
		clearQuestion(&request)
	}
	return request, s.commit(s.requestPath(project, number), request)
}
