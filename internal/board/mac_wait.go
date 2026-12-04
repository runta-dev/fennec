package board

import (
	"strings"
	"time"
	"unicode"
)

// MacWait is the person's Mac that a working request's agent needs and cannot
// reach (FEN-830): the lid is closed or it is offline. The Mac relay on the
// cloud computer sets it when a step that needs the Mac could not start, and
// clears it when that session reaches the Mac again. It only means something
// while the request is working; lists drop it otherwise.
type MacWait struct {
	Device string    `json:"device"`
	Name   string    `json:"name"`
	Since  time.Time `json:"since"`
}

// SetMacWait records that the agent of the working request run by session is
// waiting for the Mac device (waiting) or reached it again (!waiting), with a
// notice in the thread each time it changes. A request that is not working,
// or no request for session, is ErrNotFound: nothing to show the wait on.
// A wait that starts also goes to the person's phones (FEN-830).
func (s Store) SetMacWait(session, device, name string, waiting bool) (Request, error) {
	r, project, started, err := s.setMacWait(session, device, name, waiting)
	if err == nil && started {
		// Best effort, after the board lock: the thread already shows it.
		_ = s.Notify(macWaitNotification(s, r, project, name))
	}
	return r, err
}

// setMacWait records the change; started is a wait that begins now.
func (s Store) setMacWait(session, device, name string, waiting bool) (r Request, project string, started bool, err error) {
	if session == "" || !validText(session, 128) || !hexID(device) || !validText(name, 120) {
		return Request{}, "", false, ErrInvalid
	}
	unlock, lockErr := s.lock()
	if lockErr != nil {
		return Request{}, "", false, lockErr
	}
	defer unlock()
	var n int
	project, n, err = s.workingRequestOf(session)
	if err != nil {
		return Request{}, "", false, err
	}
	r, err = s.Request(project, n)
	if err != nil {
		return r, "", false, err
	}
	if r.Session != session || r.Status != Working || len(r.Messages) == 0 || len(r.Messages) >= 2000 {
		return r, "", false, ErrNotFound
	}
	now := s.now()
	var body string
	switch {
	case waiting && r.MacWait != nil && r.MacWait.Device == device:
		return r, project, false, nil
	case waiting:
		r.MacWait = &MacWait{Device: device, Name: name, Since: now}
		started = true
		body = macWaitNotice(r, name)
	case r.MacWait == nil || r.MacWait.Device != device:
		return r, project, false, nil
	default:
		r.MacWait = nil
		body = macBackNotice(r, name)
	}
	id := r.Messages[len(r.Messages)-1].ID + 1
	r.Messages = append(r.Messages, Message{UID: randomID(), RunID: session, ID: id, Author: r.Agent, Agent: r.Agent, Body: body, At: now})
	r.Updated = now
	// The notice is for people; the agent already got the relay's error.
	if r.Delivered == id-1 {
		r.Delivered = id
	}
	return r, project, started, s.commit(s.requestPath(project, n), r)
}

// workingRequestOf finds the working request whose current run is session.
func (s Store) workingRequestOf(session string) (string, int, error) {
	projects, err := s.Projects()
	if err != nil {
		return "", 0, err
	}
	for _, p := range projects {
		list, err := s.Requests(p.ID)
		if err != nil {
			continue
		}
		for _, r := range list {
			if r.Session == session && r.Status == Working {
				return p.ID, r.Number, nil
			}
		}
	}
	return "", 0, ErrNotFound
}

// threadInChinese: the person wrote the request in Chinese, so notices to
// them in its thread are in Chinese too.
func threadInChinese(r Request) bool {
	for _, c := range r.Messages[0].Body {
		if unicode.Is(unicode.Han, c) {
			return true
		}
	}
	return false
}

// hexID: a Mac device ID.
func hexID(s string) bool {
	return len(s) >= 8 && len(s) <= 64 && strings.Trim(s, "0123456789abcdef") == ""
}
