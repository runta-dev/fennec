package owner

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// FEN-420: a project's owner agent conversation outlives its run while
// its prompt cache is warm, so the next turn can go on in it (cost.go
// decides). Only a finished run leaves its conversation here, and a run
// takes it out before it starts, so at most one run of a project holds
// it: the runner already runs one agent per project, and thread events and
// the person's messages keep arriving as they did (the run hands them over
// between turns). Nothing waits for a conversation; there is no process to
// keep: a reused turn is the whole conversation sent again, which Magpie
// matches to the Claude Code it kept for it, telling it only what is new.

// ownerSession is a conversation kept for the next turn.
type ownerSession struct {
	id       string
	model    string // the model it ran on (FEN-485)
	messages []chatMessage
	last     time.Time // end of its last model call
	context  int       // its last call's prompt tokens plus its answer
	board    string    // the board it was last given
	needsYou string    // normalized needs-you context it was last given (FEN-604)
	// knowledge is the global TASTE, TASTE.md and AGENDA.md as of its last turn
	// (FEN-449, FEN-454).
	knowledge []knowledgeDocument
	seen      int // newest channel message it was given
	turns     int
	// pendingFinish is true when messages end on an unsent finish tool result
	// (FEN-525). Claude Code times out an open MCP tool call at 120s and moves
	// it to a background task whose <task-notification> strips inline images
	// (FEN-579), so flushTimer closes it cleanly before that timeout.
	pendingFinish bool
	flushTimer    *time.Timer
}

// estimates are a project's running estimates for the reuse decision.
type estimates struct {
	S       float64 // stable prefix: a fresh conversation's first cache read
	N       float64 // model calls per turn
	PerByte float64 // prompt tokens per byte of the text sent
	samples int
}

// Measured on 2026-12-01 (116 fresh runs in Magpie's usage log): the first
// call read 6.3k to 8.5k tokens from the cache (S), a run made 3 calls
// (median); the owner prompts are English with the person's Chinese.
var defaultEstimates = estimates{S: 8500, N: 3, PerByte: 0.3}

// ema blends a new sample into an estimate.
func ema(old, v float64) float64 { return 0.7*old + 0.3*v }

type sessionStore struct {
	mu        sync.Mutex
	byProject map[string]*ownerSession
	est       map[string]*estimates
}

func newSessionStore() *sessionStore {
	return &sessionStore{byProject: map[string]*ownerSession{}, est: map[string]*estimates{}}
}

// take removes and returns a project's kept conversation.
func (s *sessionStore) take(project string) *ownerSession {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	o := s.byProject[project]
	delete(s.byProject, project)
	if o != nil && o.flushTimer != nil {
		o.flushTimer.Stop()
		o.flushTimer = nil
	}
	return o
}

func (s *sessionStore) keep(project string, o *ownerSession) {
	if s == nil {
		return
	}
	s.mu.Lock()
	if prev := s.byProject[project]; prev != nil && prev != o && prev.flushTimer != nil {
		prev.flushTimer.Stop()
		prev.flushTimer = nil
	}
	s.byProject[project] = o
	s.mu.Unlock()
}

// claimForFlush atomically removes expected if it is still the project's kept
// session with an unsent finish tool result.
func (s *sessionStore) claimForFlush(project string, expected *ownerSession) bool {
	if s == nil || expected == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.byProject[project] != expected || !expected.pendingFinish {
		return false
	}
	delete(s.byProject, project)
	expected.flushTimer = nil
	return true
}

// restoreAfterFlush puts a flushed session back if no newer run replaced it.
func (s *sessionStore) restoreAfterFlush(project string, o *ownerSession) bool {
	if s == nil || o == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.byProject[project] != nil {
		return false
	}
	s.byProject[project] = o
	return true
}

// stopAll cancels any pending finish flush timers.
func (s *sessionStore) stopAll() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, o := range s.byProject {
		if o != nil && o.flushTimer != nil {
			o.flushTimer.Stop()
			o.flushTimer = nil
		}
	}
}

func (s *sessionStore) estimates(project string) estimates {
	if s == nil {
		return defaultEstimates
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.est[project]; e != nil {
		return *e
	}
	return defaultEstimates
}

// learn updates a project's estimates from a finished run: its calls per
// turn, the stable prefix a fresh conversation read (0: not fresh), and
// the tokens of the bytes its first call sent.
func (s *sessionStore) learn(project string, callsPerTurn float64, prefix int, firstTokens, firstBytes int) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.est[project]
	if e == nil {
		d := defaultEstimates
		e = &d
		s.est[project] = e
	}
	e.samples++
	if callsPerTurn > 0 {
		e.N = ema(e.N, callsPerTurn)
	}
	if prefix > 0 {
		e.S = ema(e.S, float64(prefix))
	}
	if firstTokens > 0 && firstBytes > 200 {
		e.PerByte = ema(e.PerByte, float64(firstTokens)/float64(firstBytes))
	}
}

func newSessionID(project string) string {
	var b [6]byte
	rand.Read(b[:])
	return "fennec-owner/" + project + "/" + hex.EncodeToString(b[:])
}

// usageRecord is one run's line in the project's owner-usage.jsonl, the
// token benchmark's recorded mode reads it.
type usageRecord struct {
	WakeTypes    []string                       `json:"wake_types,omitempty"`
	MessageIDs   []int                          `json:"message_ids,omitempty"`
	Components   map[string]float64             `json:"component_estimates,omitempty"`
	ToolResults  map[string]ToolResultStatistic `json:"tool_results"`
	MissingUsage int                            `json:"missing_usage_calls,omitempty"`
	Finished     time.Time                      `json:"finished,omitempty"`
	At           time.Time                      `json:"at"`
	Session      string                         `json:"session"`
	Model        string                         `json:"model,omitempty"` // FEN-485
	Reused       bool                           `json:"reused"`
	Why          string                         `json:"why,omitempty"`
	Turns        int                            `json:"turns"`
	Context      int                            `json:"context"` // C before the run (reused) or 0
	CStar        float64                        `json:"c_star,omitempty"`
	Prefix       int                            `json:"prefix,omitempty"` // S read by a fresh conversation
	Dynamic      int                            `json:"dynamic,omitempty"`
	Message      int                            `json:"message,omitempty"` // m written by a reused one
	Calls        Calls                          `json:"usage"`
	Cost         float64                        `json:"cost"`        // base input tokens, output included
	Prompt       float64                        `json:"prompt_cost"` // the same without the output
	TTL          string                         `json:"ttl"`
	Messages     int                            `json:"messages"` // channel messages handed over
}

// UsageFile is where a project's owner agent runs log their tokens.
func UsageFile(mainDir string) string { return filepath.Join(mainDir, "owner-usage.jsonl") }

func appendUsage(path string, rec usageRecord) error {
	data, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(data, '\n'))
	return err
}
