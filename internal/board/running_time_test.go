package board

import (
	"encoding/json"
	"testing"
	"time"
)

func TestRunningTimeSurvivesContinuousActivityAndResetsOnFollowUp(t *testing.T) {
	store, project, request := runningRequest(t)
	started := request.Runs[len(request.Runs)-1].Started
	activity := request.Updated
	at := activity
	store.Now = func() time.Time { return at }
	check := func(want time.Time) {
		t.Helper()
		page, err := store.RequestIndex(project.ID, 0, "", 0)
		if err != nil || len(page.Items) != 1 {
			t.Fatalf("index: %+v, %v", page, err)
		}
		for _, row := range []Request{page.Items[0].Request, summarize(request).Request, requestForMobile(request), requestForMobile(summarize(request).Request), statusReceipt(request), store.RequestForUI(request)} {
			if row.RunningSince == nil || !row.RunningSince.Equal(want) {
				t.Fatalf("running since = %v, want %v", row.RunningSince, want)
			}
			data, err := json.Marshal(row)
			var decoded Request
			if err != nil || json.Unmarshal(data, &decoded) != nil || decoded.RunningSince == nil || !decoded.RunningSince.Equal(want) {
				t.Fatalf("timestamp lost in JSON: %s, %v", data, err)
			}
		}
	}
	for tick := 1; tick <= 120; tick++ {
		at = activity.Add(time.Duration(tick) * 30 * time.Second)
		var err error
		request, err = store.Touch(project.ID, request.Number, request.Session)
		if err != nil || !request.Updated.Equal(at) {
			t.Fatalf("heartbeat: %v, %v", request.Updated, err)
		}
		check(started)
	}
	var err error
	request, err = store.FollowUp(project.ID, request.Number, "me", "Also check the phone", nil)
	if err != nil {
		t.Fatal(err)
	}
	followed := at
	check(followed)
	request, err = store.Steer(project.ID, request.Number, request.Session, []string{request.Messages[len(request.Messages)-1].UID})
	if err != nil {
		t.Fatal(err)
	}
	at = at.Add(13 * time.Minute)
	request, err = store.Touch(project.ID, request.Number, request.Session)
	if err != nil {
		t.Fatal(err)
	}
	check(followed)
	request, err = store.Complete(project.ID, request.Number, request.Session, request.Agent, "Finished", Resolved)
	if err != nil {
		t.Fatal(err)
	}
	if summarize(request).RunningSince != nil {
		t.Fatal("finished request still has a running clock")
	}
	at = at.Add(time.Hour)
	request, err = store.FollowUp(project.ID, request.Number, "me", "One more change", nil)
	if err != nil {
		t.Fatal(err)
	}
	check(at)
}

func TestRunningTimeIgnoresOutputAndUsesLatestInputOrRun(t *testing.T) {
	at := time.Date(2026, 12, 3, 8, 0, 0, 0, time.UTC)
	request := Request{Status: Working, Created: at, Updated: at.Add(time.Hour)}
	if got := request.runningSince(); got == nil || !got.Equal(at) {
		t.Fatal(got)
	}
	request.Runs = []Run{{Started: at}, {Started: at.Add(20 * time.Minute)}}
	request.Messages = []Message{
		{FollowUp: true, At: at.Add(10 * time.Minute)},
		{Agent: "codex", At: at.Add(59 * time.Minute)},
	}
	if got := request.runningSince(); got == nil || !got.Equal(request.Runs[1].Started) {
		t.Fatal(got)
	}
	request.Messages = append(request.Messages, Message{FollowUp: true, InSession: true, At: at.Add(30 * time.Minute)})
	if got := request.runningSince(); got == nil || !got.Equal(request.Messages[2].At) {
		t.Fatal(got)
	}
	for _, status := range []string{NeedsYou, Review, Resolved, Failed, Unknown} {
		request.Status = status
		if request.runningSince() != nil {
			t.Fatal(status)
		}
	}
	if got := (Request{Status: Working}).runningSince(); got != nil {
		t.Fatal(got)
	}
}
