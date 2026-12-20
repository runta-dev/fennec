package board

import (
	"context"
	"encoding/json"
	"errors"
	"fennec/internal/filewatch"
	"fennec/internal/publichttp"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

// This file and the outbox are private to the cloud board. Neither is a
// replica object. All registration changes run under the board writer lock.
type webhookEndpoint struct {
	ID      string
	Config  WebhookConfig
	Number  int
	Created time.Time
}

func (h webhookEndpoint) view() any {
	return map[string]any{"id": h.ID, "workspace_id": h.Config.Workspace, "number": h.Number, "events": h.Config.Events, "auth": h.Config.Auth}
}

func (s Store) webhookPath() string   { return filepath.Join(s.root(), "webhooks.json") }
func (s Store) webhookOutbox() string { return filepath.Join(s.root(), "webhook-outbox") }

func (s Store) webhooks() ([]webhookEndpoint, error) {
	var hooks []webhookEndpoint
	err := readJSON(s.webhookPath(), &hooks)
	if errors.Is(err, ErrNotFound) {
		err = nil
	}
	for index := range hooks {
		config := &hooks[index].Config
		config.Events = webhookEvents(config.Events)
	}
	return hooks, err
}

func (s Store) addWebhook(c WebhookConfig, r Request) (webhookEndpoint, error) {
	h := webhookEndpoint{ID: uuid.NewString(), Config: c, Number: r.Number, Created: r.Created}
	if s.Role == "local" || h.Config.Validate() != nil {
		return h, ErrInvalid
	}
	if c.Workspace != "" {
		if _, err := s.Project(c.Workspace); err != nil {
			return h, err
		}
	}
	hooks, err := s.webhooks()
	if err != nil {
		return h, err
	}
	return h, writeJSON(s.webhookPath(), append(hooks, h))
}

func (s Store) registerWebhookRoutes(mux *http.ServeMux, reply func(http.ResponseWriter, any, error)) {
	if s.Role == "local" {
		return
	}
	mux.HandleFunc("GET /v1/webhooks", func(w http.ResponseWriter, r *http.Request) {
		hooks, err := s.webhooks()
		list := []any{}
		for _, h := range hooks {
			list = append(list, h.view())
		}
		reply(w, list, err)
	})
	mux.HandleFunc("POST /v1/webhooks", func(w http.ResponseWriter, r *http.Request) {
		var c WebhookConfig
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&c) != nil {
			writeError(w, ErrInvalid)
			return
		}
		unlock, err := s.lock()
		if err != nil {
			writeError(w, err)
			return
		}
		h, err := s.addWebhook(c, Request{})
		unlock()
		reply(w, h.view(), err)
	})
	mux.HandleFunc("DELETE /v1/webhooks/{id}", func(w http.ResponseWriter, r *http.Request) {
		unlock, err := s.lock()
		if err != nil {
			writeError(w, err)
			return
		}
		defer unlock()
		hooks, err := s.webhooks()
		if err != nil {
			writeError(w, err)
			return
		}
		for i, h := range hooks {
			if h.ID == r.PathValue("id") {
				reply(w, h.view(), writeJSON(s.webhookPath(), slices.Delete(hooks, i, i+1)))
				return
			}
		}
		writeError(w, ErrNotFound)
	})
	mux.HandleFunc("POST /v1/webhooks/{id}/test", func(w http.ResponseWriter, r *http.Request) {
		hooks, err := s.webhooks()
		if err != nil {
			writeError(w, err)
			return
		}
		for _, h := range hooks {
			if h.ID == r.PathValue("id") {
				if h.Config.Validate() != nil {
					writeError(w, ErrInvalid)
					return
				}
				job := newWebhookJob(h, "webhook.test", s.now(), map[string]any{"workspace_id": h.Config.Workspace})
				ok := job.deliver(r.Context(), publichttp.Client(10*time.Second), time.Second)
				reply(w, map[string]any{"delivery_id": job.ID, "delivered": ok}, nil)
				return
			}
		}
		writeError(w, ErrNotFound)
	})
}

// Compare materialized snapshots, including writes arriving via replica sync.
// Replaying a journal or editing a title cannot re-emit an unchanged state.
func (s Store) queueWebhooks(project string, current, data []byte) error {
	if s.Role == "local" {
		return nil
	}
	hooks, err := s.webhooks()
	if err != nil || len(hooks) == 0 {
		return err
	}
	var old, r Request
	if len(current) > 0 && json.Unmarshal(current, &old) != nil || json.Unmarshal(data, &r) != nil {
		return ErrInvalid
	}
	// A request may fail during creation before there is any previous snapshot.
	if len(current) == 0 && r.Status != Working && r.Status != Failed {
		return nil
	}
	event := webhookTransition(old, r)
	if event == "" && !r.Deleted {
		return nil
	}
	p, err := s.Project(project)
	if err != nil && !r.Deleted {
		return err
	}
	kept := hooks[:0]
	for _, h := range hooks {
		c := h.Config
		match := (c.Workspace == "" || c.Workspace == project) && (h.Number == 0 || h.Number == r.Number && h.Created.Equal(r.Created))
		send := match && event != "" && slices.Contains(c.Events, event)
		if send {
			job := newWebhookJob(h, "session."+event, s.now(), webhookPayload(p, old, r, event))
			if err := writeCompactJSON(filepath.Join(s.webhookOutbox(), job.ID+".json"), job); err != nil {
				return err
			}
		}
		if h.Number == 0 || !match || !send && !r.Deleted {
			kept = append(kept, h)
		}
	}
	if len(kept) != len(hooks) {
		return writeJSON(s.webhookPath(), kept)
	}
	return nil
}

// RunWebhooks belongs to the single resident thread service. Short-lived
// agent commands only enqueue. An interrupted POST resumes with the same ID.
func (s Store) RunWebhooks(ctx context.Context) {
	s.runWebhooks(ctx, publichttp.Client(10*time.Second))
}

func (s Store) runWebhooks(ctx context.Context, client *http.Client) {
	dir := s.webhookOutbox()
	changes := filewatch.Watch(ctx, []string{s.appliedPath(), dir}, ChangePoll)
	active := map[string]bool{}
	failedRemoval := map[string]bool{}
	done := make(chan string, 8)
	for ctx.Err() == nil {
		files, _ := os.ReadDir(dir)
		for _, f := range files {
			if len(active) == cap(done) {
				break
			}
			name := f.Name()
			if active[name] || failedRemoval[name] || !strings.HasSuffix(name, ".json") {
				continue
			}
			path := filepath.Join(dir, name)
			var job webhookJob
			if readJSON(path, &job) != nil || job.Endpoint.Config.Validate() != nil {
				continue
			}
			active[name] = true
			go func() {
				ok := job.deliver(ctx, client, time.Second)
				if ok || ctx.Err() == nil {
					if !ok {
						log.Printf("webhook delivery %s failed", job.ID)
					}
					done <- name
					return
				}
			}()
		}
		select {
		case <-ctx.Done():
			return
		case <-changes:
		case name := <-done:
			delete(active, name)
			if err := os.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
				// A failed unlink must not cause an unbounded resend loop.
				failedRemoval[name] = true
				log.Print("could not remove completed webhook delivery")
			}
		}
	}
}
