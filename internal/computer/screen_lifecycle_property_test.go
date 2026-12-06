//go:build linux

package computer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fennec/internal/board"
	"fennec/internal/proptest"
)

// A screen's /view-status never reads active once its board message is done,
// failed or gone, and an active screen with no input for the idle limit reads
// idle.
func TestPropertyScreenViewStateFollowsBoardAndIdleLimit(t *testing.T) {
	proptest.Run(t, 30, func(t *testing.T, r *rand.Rand) {
		store := board.Store{Home: t.TempDir(), Role: "cloud"}
		project, err := store.CreateProject(board.Project{Name: "View state"})
		if err != nil {
			t.Fatal(err)
		}
		id := strings.Repeat("d", 32)
		if _, err := store.PostComputer(project.ID, "Continue", id); err != nil {
			t.Fatal(err)
		}
		boardState := proptest.Pick(r, "active", "active", "done", "failed", "missing")
		if boardState == "done" || boardState == "failed" {
			if err := store.FinishComputer(project.ID, id, boardState); err != nil {
				t.Fatal(err)
			}
		}
		record := &Record{ID: id, Project: project.ID, State: proptest.Pick(r, "active", "active", "done", "failed")}
		if boardState == "missing" {
			record.ID = strings.Repeat("e", 32)
		}
		age := proptest.Pick(r, "never", "recent", "stale")
		switch age {
		case "recent":
			record.lastInput = time.Now().Add(-time.Second)
		case "stale":
			record.lastInput = time.Now().Add(-2 * time.Hour)
		}
		service := &Service{Home: store.Home, records: map[string]*Record{id: record}, idleTimeout: time.Hour, screenEnded: make(chan struct{}, 1)}
		want := "active"
		switch {
		case boardState == "missing":
			want = "closed"
		case boardState != "active":
			want = boardState
		case record.State != "active":
			want = record.State
		case age == "stale":
			want = "idle"
		}
		scenario := fmt.Sprintf("board=%s record=%s input=%s", boardState, record.State, age)
		response := httptest.NewRecorder()
		service.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "http://computer.fennec/view-status?id="+id, nil))
		var got struct {
			State string `json:"state"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil || got.State != want {
			t.Fatalf("%s: view-status %d %q, want state %q", scenario, response.Code, response.Body.String(), want)
		}
	})
}

// After every unexpected exit of the shared browser the service keeps trying
// until a fresh about:blank browser is running again, however many relaunch
// attempts fail first.
func TestPropertySharedBrowserRelaunchesAfterEveryExit(t *testing.T) {
	proptest.Run(t, 8, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		profile := filepath.Join(home, "profile")
		if err := os.MkdirAll(profile, 0o700); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		failures := make([]int, 1+r.Intn(3))
		for i := range failures {
			failures[i] = r.Intn(3)
		}
		newSession := func(n int) (*Session, chan struct{}) {
			done := make(chan struct{})
			return &Session{Display: fmt.Sprintf(":%d", 70+n), Root: filepath.Join(home, fmt.Sprintf("runtime-%d", n)), Profile: profile, done: []chan struct{}{done}}, done
		}
		first, firstDone := newSession(0)
		started := make(chan *Session, 1)
		dones := map[*Session]chan struct{}{first: firstDone}
		exit, attempts, launched := 0, 0, 0
		service := &Service{
			Home:           home,
			shared:         first,
			records:        map[string]*Record{},
			ctx:            ctx,
			screenEnded:    make(chan struct{}, 1),
			recoveryDelays: []time.Duration{time.Millisecond},
			startSession: func(_ context.Context, initialURL string) (*Session, error) {
				if initialURL != "about:blank" {
					t.Errorf("relaunch opened %q", initialURL)
				}
				attempts++
				if attempts <= failures[exit] {
					return nil, errors.New("chromium did not start")
				}
				launched++
				session, done := newSession(launched)
				dones[session] = done
				started <- session
				return session, nil
			},
		}
		go service.watchShared(first)
		current := first
		for i := range failures {
			for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(time.Millisecond) {
				service.mu.Lock()
				busy := service.relaunching
				service.mu.Unlock()
				if !busy {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("exit %d: the previous relaunch never finished", i)
				}
			}
			service.mu.Lock()
			exit, attempts = i, 0
			done := dones[current]
			service.mu.Unlock()
			close(done)
			select {
			case next := <-started:
				for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(time.Millisecond) {
					if state, err := loadSessionState(home); err == nil && state.Display == next.Display {
						break
					}
					if time.Now().After(deadline) {
						t.Fatalf("exit %d: the saved browser state never named the relaunch on %s", i+1, next.Display)
					}
				}
				if !next.Running() {
					t.Fatalf("exit %d: the relaunched browser was closed", i+1)
				}
				current = next
			case <-time.After(2 * time.Second):
				t.Fatalf("exit %d of %v: no relaunch after %d failed attempts", i+1, failures, failures[i])
			}
		}
	})
}
