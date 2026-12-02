package board

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"strconv"
	"testing"
	"time"
)

type watchEvent struct {
	Type     string            `json:"type"`
	Project  string            `json:"project"`
	Reset    bool              `json:"reset"`
	Requests []Summary         `json:"requests"`
	Order    []int             `json:"order"`
	Changed  []Summary         `json:"changed"`
	Projects []json.RawMessage `json:"projects"`
	Number   int               `json:"number"`
	Thread   *Request          `json:"thread"`
	Error    string            `json:"error"`
}

func TestWatchPushesOnlyWhatChanged(t *testing.T) {
	tick, rescan := WatchTick, WatchRescan
	WatchTick, WatchRescan = 10*time.Millisecond, time.Hour
	defer func() { WatchTick, WatchRescan = tick, rescan }()

	home := t.TempDir()
	s := Store{Home: home}
	p, err := s.CreateProject(Project{Name: "Watch"})
	if err != nil {
		t.Fatal(err)
	}
	first, err := s.CreateRequest(p.ID, "me", "First", "one")
	if err != nil {
		t.Fatal(err)
	}

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- Watch(ctx, home, inR, outW); outW.Close() }()
	events := bufio.NewScanner(outR)
	events.Buffer(nil, 1<<20)
	next := func() watchEvent {
		t.Helper()
		got := make(chan watchEvent, 1)
		go func() {
			var e watchEvent
			if events.Scan() {
				json.Unmarshal(events.Bytes(), &e)
			}
			got <- e
		}()
		select {
		case e := <-got:
			return e
		case <-time.After(5 * time.Second):
			t.Fatal("no event")
			return watchEvent{}
		}
	}
	subscribe := func(project string, thread int) {
		line, _ := json.Marshal(watchSub{Project: project, Thread: thread})
		inW.Write(append(line, '\n'))
	}

	if e := next(); e.Type != "projects" || len(e.Projects) != 1 {
		t.Fatalf("first event = %+v, want the projects", e)
	}
	subscribe(p.ID, 0)
	if e := next(); e.Type != "requests" || !e.Reset || len(e.Requests) != 1 || e.Requests[0].Title != "First" {
		t.Fatalf("after subscribing: %+v, want the whole list", e)
	}

	// A new request: only that row, plus the order; the counts in the
	// project list change too.
	second, err := s.CreateRequest(p.ID, "me", "Second", "two")
	if err != nil {
		t.Fatal(err)
	}
	var delta watchEvent
	for i := 0; i < 2; i++ {
		if e := next(); e.Type == "requests" {
			delta = e
		}
	}
	if delta.Reset || len(delta.Changed) != 1 || delta.Changed[0].Number != second.Number || len(delta.Order) != 2 {
		t.Fatalf("after a new request: %+v, want one changed row and two numbers", delta)
	}

	// Following a thread sends it, and a reply sends it again.
	subscribe(p.ID, first.Number)
	if e := next(); e.Type != "thread" || e.Thread == nil || e.Thread.Title != "First" {
		t.Fatalf("after following a thread: %+v", e)
	}
	if _, err := s.Reply(p.ID, first.Number, "me", "", "more"); err != nil {
		t.Fatal(err)
	}
	sawThread := false
	for i := 0; i < 3 && !sawThread; i++ {
		e := next()
		sawThread = e.Type == "thread" && e.Thread != nil && len(e.Thread.Messages) == 2
	}
	if !sawThread {
		t.Fatal("the reply did not send the thread again")
	}

	// Closing standard input (the phone hung up) ends it.
	inW.Close()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Watch kept running after its input closed")
	}
}

// FEN-248: a client that comes back with the rows it kept ("have") gets only
// what changed since, not the whole list again; rows carry only their latest
// run.
func TestWatchSendsOnlyChangesAgainstWhatTheClientHas(t *testing.T) {
	tick, rescan := WatchTick, WatchRescan
	WatchTick, WatchRescan = 10*time.Millisecond, time.Hour
	defer func() { WatchTick, WatchRescan = tick, rescan }()

	home := t.TempDir()
	s := Store{Home: home}
	p, err := s.CreateProject(Project{Name: "Watch"})
	if err != nil {
		t.Fatal(err)
	}
	for _, title := range []string{"One", "Two", "Three"} {
		if _, err := s.CreateRequest(p.ID, "me", title, title); err != nil {
			t.Fatal(err)
		}
	}

	// open runs a stream, subscribes with have, and returns the first list.
	open := func(have map[string]string) (map[string]any, func()) {
		t.Helper()
		inR, inW := io.Pipe()
		outR, outW := io.Pipe()
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { Watch(ctx, home, inR, outW); outW.Close(); close(done) }()
		// stop waits for Watch to return, so the deferred restore of
		// WatchTick/WatchRescan can't race its reads (FEN-561).
		stop := func() {
			cancel()
			outR.Close()
			inW.Close()
			<-done
		}
		line, _ := json.Marshal(watchSub{Project: p.ID, Have: have})
		go inW.Write(append(line, '\n'))
		events := bufio.NewScanner(outR)
		events.Buffer(nil, 1<<20)
		got := make(chan map[string]any, 1)
		go func() {
			for events.Scan() {
				var e map[string]any
				json.Unmarshal(events.Bytes(), &e)
				if e["type"] == "requests" {
					e["line"] = append([]byte(nil), events.Bytes()...)
					got <- e
					return
				}
			}
		}()
		select {
		case e := <-got:
			return e, stop
		case <-time.After(5 * time.Second):
			stop()
			t.Fatal("no requests event")
			return nil, nil
		}
	}

	first, stop := open(nil)
	stop()
	if first["reset"] != true {
		t.Fatalf("no have: %v, want the whole list", first)
	}
	// What the client keeps: each row as sent, and its digest.
	have := map[string]string{}
	var rows struct {
		Requests []json.RawMessage `json:"requests"`
	}
	json.Unmarshal(first["line"].([]byte), &rows)
	for _, raw := range rows.Requests {
		var head struct{ Number int }
		json.Unmarshal(raw, &head)
		have[strconv.Itoa(head.Number)] = WatchRowDigest(raw)
	}
	if len(have) != 3 {
		t.Fatalf("have = %v, want 3 rows", have)
	}

	// Nothing changed: an empty delta with the order, not the list.
	e, stop := open(have)
	stop()
	if e["reset"] == true || len(e["changed"].([]any)) != 0 || len(e["order"].([]any)) != 3 {
		t.Fatalf("unchanged board: %v, want order and no rows", e)
	}

	// One row changed and one is gone: just that row, and an order without
	// the deleted one.
	if _, err := s.Reply(p.ID, 2, "me", "", "more"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteRequest(p.ID, 3); err != nil {
		t.Fatal(err)
	}
	e, stop = open(have)
	stop()
	changed := e["changed"].([]any)
	if e["reset"] == true || len(changed) != 1 || changed[0].(map[string]any)["number"].(float64) != 2 || len(e["order"].([]any)) != 2 {
		t.Fatalf("after a reply and a delete: %v, want row 2 and order [1 2]", e)
	}

	// A stale have for a project that is now empty still gets an order.
	for _, n := range []int{1, 2} {
		if err := s.DeleteRequest(p.ID, n); err != nil {
			t.Fatal(err)
		}
	}
	e, stop = open(have)
	stop()
	if e["reset"] == true || len(e["order"].([]any)) != 0 {
		t.Fatalf("emptied project: %v, want an empty order", e)
	}
}

func TestLatestRunOnly(t *testing.T) {
	row := json.RawMessage(`{"number":7,"runs":[{"id":"a","state":"resolved"},{"id":"b","state":"working"}],"title":"x"}`)
	var got struct {
		Number int `json:"number"`
		Runs   []struct {
			ID string `json:"id"`
		} `json:"runs"`
		Title string `json:"title"`
	}
	if err := json.Unmarshal(latestRunOnly(row), &got); err != nil {
		t.Fatal(err)
	}
	if got.Number != 7 || got.Title != "x" || len(got.Runs) != 1 || got.Runs[0].ID != "b" {
		t.Fatalf("latestRunOnly = %+v, want only run b", got)
	}
	one := json.RawMessage(`{"number":8,"runs":[{"id":"a"}]}`)
	if string(latestRunOnly(one)) != string(one) {
		t.Fatal("a row with one run should pass through unchanged")
	}
}
