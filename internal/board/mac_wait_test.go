package board

import (
	"errors"
	"strings"
	"testing"
)

const testMac = "5d4282fd9e41e0dc1f42f5ee126e6eb7"

func TestMacWaitShowsOnceAndClearsWhenTheMacIsBack(t *testing.T) {
	store, p, r := runningRequest(t)
	before := len(r.Messages)
	got, err := store.SetMacWait("calm-fox", testMac, "Jordans-MacBook-Pro", true)
	if err != nil {
		t.Fatal(err)
	}
	if got.MacWait == nil || got.MacWait.Device != testMac || got.MacWait.Name != "Jordans-MacBook-Pro" || got.MacWait.Since.IsZero() {
		t.Fatalf("wait not recorded: %+v", got.MacWait)
	}
	notice := got.Messages[len(got.Messages)-1]
	if len(got.Messages) != before+1 || !strings.Contains(notice.Body, "Waiting for Jordans-MacBook-Pro") || !strings.Contains(notice.Body, "continues automatically") || notice.RunID != "calm-fox" {
		t.Fatalf("notice: %+v", notice)
	}
	if got.Status != Working || got.Runs[len(got.Runs)-1].State != "running" || got.Delivered != notice.ID {
		t.Fatalf("waiting changed the run or would be typed into the session: %+v", got)
	}
	// Every later command that cannot reach the Mac reports it again.
	if got, _ = store.SetMacWait("calm-fox", testMac, "Jordans-MacBook-Pro", true); len(got.Messages) != before+1 {
		t.Fatalf("repeated wait added notices: %d", len(got.Messages))
	}
	list, _ := store.Requests(p.ID)
	if len(list) != 1 || list[0].MacWait == nil {
		t.Fatalf("lists do not carry the wait: %+v", list)
	}

	got, err = store.SetMacWait("calm-fox", testMac, "Jordans-MacBook-Pro", false)
	if err != nil || got.MacWait != nil || !strings.Contains(got.Messages[len(got.Messages)-1].Body, "back online") {
		t.Fatalf("not cleared: %+v, %v", got, err)
	}
	if got, _ = store.SetMacWait("calm-fox", testMac, "Jordans-MacBook-Pro", false); len(got.Messages) != before+2 {
		t.Fatalf("a reachable Mac without a wait added a notice: %d", len(got.Messages))
	}
}

func TestMacWaitOnlyForTheWorkingRun(t *testing.T) {
	store, p, r := runningRequest(t)
	if _, err := store.SetMacWait("other-run", testMac, "Mac", true); !errors.Is(err, ErrNotFound) {
		t.Fatal("another session's wait landed on this request", err)
	}
	if _, err := store.SetMacWait("calm-fox", "not-a-device", "Mac", true); !errors.Is(err, ErrInvalid) {
		t.Fatal("accepted an invalid device", err)
	}
	if _, err := store.SetMacWait("calm-fox", testMac, "Mac", true); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Complete(p.ID, r.Number, "calm-fox", "claude", "Done.", Resolved); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetMacWait("calm-fox", testMac, "Mac", false); !errors.Is(err, ErrNotFound) {
		t.Fatal("a finished request took a notice", err)
	}
	list, _ := store.Requests(p.ID)
	if list[0].MacWait != nil {
		t.Fatalf("a finished request still lists a Mac wait: %+v", list[0].MacWait)
	}
}

func TestMacWaitNoticeFollowsThePersonsLanguage(t *testing.T) {
	store, p, _ := runningRequest(t)
	r, _ := store.CreateRequest(p.ID, "me", "等 Mac 时推送提醒", "")
	if _, err := store.Reconcile(p.ID, r.Number, "green-leaf", "live"); err != nil {
		t.Fatal(err)
	}
	got, err := store.SetMacWait("green-leaf", testMac, "Jordans-MacBook-Pro", true)
	if err != nil {
		t.Fatal(err)
	}
	if body := got.Messages[len(got.Messages)-1].Body; !strings.HasPrefix(body, "在等 Jordans-MacBook-Pro") || !strings.Contains(body, "自动继续") {
		t.Fatalf("notice: %q", body)
	}
}
