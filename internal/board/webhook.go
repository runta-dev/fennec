package board

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fennec/internal/publichttp"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
)

// WebhookConfig is write-only on the API. The URL itself may contain credentials.
type WebhookConfig struct {
	URL       string   `json:"url"`
	Secret    string   `json:"secret,omitempty"`
	Auth      string   `json:"auth,omitempty"`
	Events    []string `json:"events,omitempty"`
	Workspace string   `json:"workspace_id,omitempty"`
}

func (c *WebhookConfig) Validate() error {
	u, err := url.Parse(c.URL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" || len(c.URL) > 4096 || len(c.Secret) > 4096 {
		return ErrInvalid
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return ErrInvalid
	}
	if ip, e := netip.ParseAddr(host); e == nil && !publichttp.PublicAddress(ip) {
		return ErrInvalid
	}
	if c.Auth == "" && c.Secret != "" {
		c.Auth = "hmac"
	}
	if c.Auth != "" && (c.Secret == "" || c.Auth != "hmac" && c.Auth != "bearer") {
		return ErrInvalid
	}
	if c.Auth == "bearer" && strings.IndexFunc(c.Secret, func(r rune) bool { return r < 33 || r > 126 }) >= 0 {
		return ErrInvalid
	}
	if c.Workspace != "" && !projectID.MatchString(c.Workspace) {
		return ErrInvalid
	}
	for _, e := range c.Events {
		switch e {
		case Resolved, Review, "needs-you", Failed, "stopped":
		default:
			return ErrInvalid
		}
	}
	return nil
}

func webhookTransition(old, r Request) string {
	if r.Deleted {
		return ""
	}
	if r.Status == NeedsYou && r.FailureCode == FailureCodeStopped && old.FailureCode != FailureCodeStopped {
		return "stopped"
	}
	if q := r.Question; q != nil && r.Answer == nil && r.Status == NeedsYou {
		if old.Question == nil || q.ID != old.Question.ID || q.ID == "" && q.Text != old.Question.Text {
			return "needs-you"
		}
	}
	if r.Status == NeedsYou && r.Ask != nil && (old.Ask == nil || *r.Ask != *old.Ask) {
		return "needs-you"
	}
	if old.Status == r.Status {
		return ""
	}
	switch r.Status {
	case Review, Resolved, Failed, "stopped":
		return r.Status
	case NeedsYou:
		// Ask and SetQuestion are separate commits. Wait for the actual prompt.
		if !r.Asking() || r.Question != nil {
			return "needs-you"
		}
	}
	return ""
}

func webhookPreview(s string) string {
	if len(s) <= 4096 {
		return s
	}
	return strings.ToValidUTF8(s[:4096], "")
}

type webhookJob struct {
	ID       string
	Event    string
	Endpoint webhookEndpoint
	Body     []byte
}

func newWebhookJob(h webhookEndpoint, event string, at time.Time, payload map[string]any) webhookJob {
	id := uuid.NewString()
	payload["event"], payload["delivery_id"], payload["timestamp"] = event, id, at.UTC()
	body, _ := json.Marshal(payload)
	return webhookJob{id, event, h, body}
}

func webhookPayload(p Project, old, r Request, event string) map[string]any {
	model, location := r.Model, r.RunLocation
	if n := len(r.Runs); n > 0 {
		run := r.Runs[n-1]
		if run.Model != "" {
			model = run.Model
		}
		if run.Location != "" {
			location = run.Location
		}
	}
	body := map[string]any{
		"workspace_id": p.ID, "workspace_key": p.Key, "number": r.Number,
		"thread_id": fmt.Sprintf("%s-%d", p.Key, r.Number), "session_id": r.ExecutionSession(),
		"title": r.Title, "status": r.Status, "previous_status": old.Status,
		"agent": r.Agent, "model": model, "run_location": location, "done_at": r.DoneAt,
	}
	message, hasReport := LastAgentMessage(r)
	if hasReport && (message.RunID == "" || message.RunID == r.Session) {
		body["summary"] = webhookPreview(message.Body)
	} else if len(r.Messages) > 0 {
		body["last_message_preview"] = webhookPreview(r.Messages[len(r.Messages)-1].Body)
	}
	if event == Failed {
		failure := r.Failure
		if failure == "" {
			failure, _ = body["summary"].(string)
		}
		body["error"] = webhookPreview(failure)
	}
	if event == "needs-you" {
		if q := r.Question; q != nil && r.Answer == nil {
			body["waiting_question"] = q
			if raw, _ := json.Marshal(q); len(raw) > 4096 {
				body["waiting_question"] = map[string]string{"id": webhookPreview(q.ID), "text": webhookPreview(q.Text)}
			}
		} else {
			body["waiting_question"] = map[string]string{"text": Waiting(r)}
		}
	}
	return body
}

func (j webhookJob) deliver(ctx context.Context, client *http.Client, backoff time.Duration) bool {
	c := j.Endpoint.Config
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return false
			case <-time.After(backoff):
			}
			backoff *= 2
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL, bytes.NewReader(j.Body))
		if err != nil {
			return false
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Fennec-Event", j.Event)
		req.Header.Set("X-Fennec-Delivery-Id", j.ID)
		switch c.Auth {
		case "bearer":
			req.Header.Set("Authorization", "Bearer "+c.Secret)
		case "hmac":
			t := time.Now().Unix()
			mac := hmac.New(sha256.New, []byte(c.Secret))
			fmt.Fprintf(mac, "%d.", t)
			mac.Write(j.Body)
			req.Header.Set("X-Fennec-Signature", fmt.Sprintf("t=%d,v1=%x", t, mac.Sum(nil)))
		}
		res, err := client.Do(req)
		if err != nil {
			if errors.Is(err, publichttp.ErrBlocked) {
				return false
			}
			continue
		}
		res.Body.Close()
		if res.StatusCode != 429 && res.StatusCode < 500 {
			return res.StatusCode >= 200 && res.StatusCode < 300
		}
	}
	return false
}
