package board

import (
	"bytes"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
)

// An unconfirmed run waits for an explicit retry: it starts a new run at
// once, and the old session can no longer complete it.
func TestRetryStartsUnconfirmedRequestAgain(t *testing.T) {
	store, p, r := unconfirmedRun(t)
	got, err := store.Retry(p.ID, r.Number)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != Working || got.Failure != "" || got.Session != "new-run" || got.RunLocation != "cloud" || len(got.Runs) != 2 || !got.Starting() {
		t.Fatalf("not started again: %+v", got)
	}
	if q, _ := store.Running(); len(q) != 1 || q[0].Working != 1 || len(q[0].Active) != 1 || q[0].Active[0].Session != "new-run" {
		t.Fatalf("running = %+v", q)
	}
	if _, err := store.Complete(p.ID, r.Number, "calm-fox", "claude", "late", Resolved); !errors.Is(err, ErrConflict) {
		t.Fatal("old session completed the retried request", err)
	}
	if _, err := store.Retry(p.ID, r.Number); !errors.Is(err, ErrConflict) {
		t.Fatal("retried a running request", err)
	}
}

func TestAgentCommandListsAndRetries(t *testing.T) {
	store, p, r := unconfirmedRun(t)
	var out bytes.Buffer
	if err := AgentCommand(store.Home, []string{"list", p.ID}, nil, &out); err != nil {
		t.Fatal(err)
	}
	var items []ThreadItem
	if err := json.Unmarshal(out.Bytes(), &items); err != nil || len(items) != 1 {
		t.Fatalf("list = %s (%v)", out.Bytes(), err)
	}
	if it := items[0]; it.Ref != p.Key+"-"+strconv.Itoa(r.Number) || it.Status != Unknown || it.Session != "calm-fox" || it.Failure == "" {
		t.Fatalf("item = %+v", it)
	}
	out.Reset()
	if err := AgentCommand(store.Home, []string{"retry", p.ID, strconv.Itoa(r.Number)}, nil, &out); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.Request(p.ID, r.Number); got.Status != Working || !got.Starting() || got.Session == "calm-fox" {
		t.Fatalf("status = %s", got.Status)
	}
	err := AgentCommand(store.Home, []string{"retry", p.ID, strconv.Itoa(r.Number)}, nil, &out)
	if err == nil || !strings.Contains(err.Error(), "is working") {
		t.Fatalf("retrying a running request: %v", err)
	}
	if err := AgentCommand(store.Home, []string{"retry", p.ID, "99"}, nil, &out); err == nil {
		t.Fatal("retried a missing request")
	}
}

// A person can close an unconfirmed request without retrying it; marking it
// done reclaims its session like any other.
func TestResolveUnconfirmedRequest(t *testing.T) {
	store, p, r := unconfirmedRun(t)
	got, err := store.Change(p.ID, r.Number, Resolved)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != Resolved || !got.Reclaim {
		t.Fatalf("not resolved: %+v", got)
	}
}
