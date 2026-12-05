package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"fennec/internal/board"
)

// fixtureInfo is written next to the generated board, and copied into every
// results file, so a reading names the board it was taken on.
type fixtureInfo struct {
	Projects      int    `json:"projects"`
	Threads       int    `json:"threads"`
	Project       string `json:"project"`
	Number        int    `json:"number"`
	Session       string `json:"session"`
	Agent         string `json:"agent"`
	Events        int    `json:"events"`
	JournalBytes  int64  `json:"journal_bytes"`
	ChannelPosts  int    `json:"channel_posts"`
	GeneratedUTC  string `json:"generated_utc"`
	GeneratorNote string `json:"generator_note"`
}

const fixtureInfoFile = "bench-fixture.json"

// fixture builds a cloud board shaped like the largest real account the
// performance guard records (FEN-836: 633 threads and a 26 MB, 61,000-event
// replica.json). Projects, threads and their runs are made through the
// board's own API; the bulk of the journal is agent progress messages, in
// the exact event shape a `thread progress` commit appends, added in one
// pass and materialized once (writing them one by one rewrites the whole
// journal per message, which is the cost being measured).
func fixture(args []string) error {
	fs := flag.NewFlagSet("fixture", flag.ExitOnError)
	home := fs.String("home", "", "empty directory to create the board home in")
	projects := fs.Int("projects", 30, "projects")
	threads := fs.Int("threads", 633, "threads, all in the first project")
	events := fs.Int("events", 61000, "journal events to reach with progress messages")
	posts := fs.Int("channel-posts", 200, "main channel messages in the first project")
	oldLayout := fs.Bool("old-layout", false, "leave the journal in the layout builds before the header-first one wrote (events before seen, no count)")
	fs.Parse(args)
	if *home == "" {
		return errors.New("-home is required")
	}
	if entries, err := os.ReadDir(*home); err == nil && len(entries) > 0 {
		return fmt.Errorf("%s is not empty", *home)
	}
	sessions := make([]string, *threads)
	for i := range sessions {
		sessions[i] = fmt.Sprintf("run-%04d", i+1)
	}
	s := board.Store{Home: *home, Role: "cloud", RunID: board.RunIDs(sessions...)}
	var project string
	for i := 0; i < *projects; i++ {
		p, err := s.CreateProject(board.Project{Name: fmt.Sprintf("Project %d", i)})
		if err != nil {
			return err
		}
		if i == 0 {
			project = p.ID
		}
	}
	body := strings.Repeat("A request about as long as the real ones, with steps and context. ", 12)
	for i := 0; i < *posts; i++ {
		if _, err := s.PostMain(project, "you", body, i%2 == 1); err != nil {
			return err
		}
	}
	for i := 0; i < *threads; i++ {
		r, err := s.CreateRequest(project, "you", fmt.Sprintf("Thread %d", i+1), body)
		if err != nil {
			return err
		}
		if _, err := s.Reconcile(project, r.Number, r.Session, "live"); err != nil {
			return fmt.Errorf("start thread %d: %w", r.Number, err)
		}
		if i%100 == 99 {
			fmt.Fprintf(os.Stderr, "fixture: %d threads\n", i+1)
		}
	}
	journal := filepath.Join(*home, ".fen", "board", "replica.json")
	var state board.ReplicaState
	data, err := os.ReadFile(journal)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, &state); err != nil {
		return err
	}
	requests := make([]board.Request, *threads)
	for i := range requests {
		if requests[i], err = s.Request(project, i+1); err != nil {
			return err
		}
	}
	at := time.Now().UTC().Add(-30 * 24 * time.Hour)
	for round := 0; len(state.Events) < *events; round++ {
		for i := 0; i < *threads && len(state.Events) < *events; i++ {
			r, number := requests[i], i+1
			at = at.Add(time.Second)
			object := fmt.Sprintf("projects/%s/requests/%d.json", project, number)
			id := len(r.Messages) + 1 + round
			message := board.Message{UID: randomHex(), RunID: r.Session, ID: id, Author: r.Agent, Agent: r.Agent, At: at,
				Body: fmt.Sprintf("Progress %d on thread %d: built the change, ran the focused tests and pushed; waiting for the batch build to finish before verifying on the installed app. %s", id, number, strings.Repeat("Details of what was checked. ", 8))}
			row, err := json.Marshal(message)
			if err != nil {
				return err
			}
			updated, _ := json.Marshal(at)
			state.Clock++
			state.Events = append(state.Events, board.Mutation{Version: board.Version{Clock: state.Clock, Origin: state.ID}, Object: object, Fields: map[string]json.RawMessage{"updated": updated}})
			state.Clock++
			state.Events = append(state.Events, board.Mutation{Version: board.Version{Clock: state.Clock, Origin: state.ID}, Object: object, Fields: map[string]json.RawMessage{"messages": json.RawMessage("[" + string(row) + "]")}})
		}
	}
	state.Seen[state.ID] = state.Clock
	encoded, err := json.Marshal(state)
	if err != nil {
		return err
	}
	if err := os.WriteFile(journal, append(encoded, '\n'), 0600); err != nil {
		return err
	}
	// A count that differs from the journal's makes the next board lock
	// materialize every object from it, once.
	if err := os.Remove(filepath.Join(*home, ".fen", "board", "replica-applied.json")); err != nil {
		return err
	}
	if err := s.Recover(); err != nil {
		return err
	}
	// What earlier agent commands leave behind on a board in use: every
	// project's thread mirror and, from builds that keep one, its derived
	// digest.
	all, err := s.Projects()
	if err != nil {
		return err
	}
	for _, p := range all {
		if err := board.AgentCommand(*home, []string{"threads", p.ID}, strings.NewReader(""), io.Discard); err != nil {
			return err
		}
	}
	if *oldLayout {
		if err := writeOldLayout(journal); err != nil {
			return err
		}
	}
	r, err := s.Request(project, 1)
	if err != nil {
		return err
	}
	info, err := os.Stat(journal)
	if err != nil {
		return err
	}
	meta := fixtureInfo{
		Projects: *projects, Threads: *threads, Project: project, Number: 1, Session: r.Session, Agent: r.Agent,
		Events: len(state.Events), JournalBytes: info.Size(), ChannelPosts: *posts,
		GeneratedUTC:  time.Now().UTC().Format(time.RFC3339),
		GeneratorNote: "synthetic; sized like FEN-836's account (633 threads, 26 MB / 61,000-event replica.json)",
	}
	out, _ := json.MarshalIndent(meta, "", "  ")
	if err := os.WriteFile(filepath.Join(*home, fixtureInfoFile), append(out, '\n'), 0600); err != nil {
		return err
	}
	fmt.Printf("%s\n", out)
	return nil
}

// writeOldLayout rewrites the journal, same events, as builds before the
// header-first layout wrote it: {"id","clock","events","seen"}.
func writeOldLayout(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var state board.ReplicaState
	if err := json.Unmarshal(data, &state); err != nil {
		return err
	}
	id, _ := json.Marshal(state.ID)
	events, err := json.Marshal(state.Events)
	if err != nil {
		return err
	}
	seen, _ := json.Marshal(state.Seen)
	return os.WriteFile(path, fmt.Appendf(nil, `{"id":%s,"clock":%d,"events":%s,"seen":%s}`+"\n", id, state.Clock, events, seen), 0600)
}

func randomHex() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}
