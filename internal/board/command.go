package board

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"

	"fennec/internal/boardwire"
)

// Command runs `fennec-terminal reply` and `fennec-terminal request` for agents
// on the cloud computer (~/.local/fennec/bin/fennec-terminal).
//
//	fennec-terminal request FEN-42            print the request and its thread
//	fennec-terminal reply FEN-42 "Fixed: …"  answer; the request then needs the person
//	fennec-terminal reply FEN-42 -            read the answer from standard input
func Command(home, name string, args []string, stdin io.Reader, out io.Writer) error {
	digestWrites.Store(true)
	s := Store{Home: home}
	switch name {
	case "request":
		if len(args) != 1 {
			return fmt.Errorf("usage: fennec-terminal request KEY-n")
		}
		p, n, err := s.Find(args[0])
		if err != nil {
			return fmt.Errorf("no request %s: %w", args[0], err)
		}
		r, err := s.Request(p.ID, n)
		if err != nil {
			return err
		}
		fmt.Fprint(out, Thread(p, r))
		return nil
	case "reply":
		flags := flag.NewFlagSet("reply", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		agent := flags.String("agent", "", "agent answering (defaults to the request's agent)")
		if err := flags.Parse(args); err != nil || flags.NArg() != 2 {
			return fmt.Errorf("usage: fennec-terminal reply [--agent name] KEY-n message|-")
		}
		p, n, err := s.Find(flags.Arg(0))
		if err != nil {
			return fmt.Errorf("no request %s: %w", flags.Arg(0), err)
		}
		body := flags.Arg(1)
		if body == "-" {
			data, err := io.ReadAll(io.LimitReader(stdin, maxBody+1))
			if err != nil {
				return err
			}
			body = string(data)
		}
		r, err := s.Request(p.ID, n)
		if err != nil {
			return err
		}
		if *agent == "" {
			*agent = r.Agent
		}
		if *agent == "" {
			*agent = "claude"
		}
		if _, err = s.Reply(p.ID, n, *agent, *agent, strings.TrimSpace(body)); errors.Is(err, ErrInvalid) {
			return fmt.Errorf("the reply is empty, too long, or the agent is unknown")
		} else if err != nil {
			return err
		}
		fmt.Fprintf(out, "Replied to %s-%d.\n", p.Key, n)
		return nil
	}
	return fmt.Errorf("unknown command")
}

// Thread is a request as plain text: what an agent is given to work on and
// what `fennec-terminal request` prints.
func Thread(p Project, r Request) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s-%d: %s\n", p.Key, r.Number, r.Title)
	fmt.Fprintf(&b, "Project: %s", p.Name)
	if p.Repository != "" {
		fmt.Fprintf(&b, " (github.com/%s)", p.Repository)
	}
	fmt.Fprintf(&b, "\nStatus: %s\n", r.Status)
	// FEN-473: times are in the person's time zone, with the offset, like
	// the owner agent's ("2026-12-01 22:30 (UTC+8)").
	loc := p.Location()
	if r.Status == Resolved {
		if at := r.CompletionTime(); !at.IsZero() {
			fmt.Fprintf(&b, "Done at: %s\n", LocalTime(at, loc, "2006-01-02 15:04:05"))
		} else {
			b.WriteString("Done at: unavailable (no recorded completion time)\n")
		}
	}
	for i, m := range r.Messages {
		fmt.Fprintf(&b, "\n--- %s, %s\n%s\n", m.Who(), LocalTime(m.At, loc, "2006-01-02 15:04"), m.Body)
		if i == 0 && r.Origin != nil && strings.TrimSpace(r.Origin.Body) != "" {
			// FEN-330: what the person said in the channel, in their words.
			fmt.Fprintf(&b, "\n--- %s in the project's channel (their own words), %s\n%s\n", r.Origin.Author, LocalTime(r.Origin.At, loc, "2006-01-02 15:04"), r.Origin.Body)
		}
	}
	return b.String()
}

// Call runs one board API call on this computer through Handler, for
// `fennec-terminal board-call METHOD PATH` (the body, if any, on standard
// input). It prints the JSON reply; an error status fails with its message.
// The Fennec desktop app uses it when it runs on the cloud computer itself;
// on a Mac it uses the daemon's board.call.
func Call(home, method, path string, body io.Reader, out io.Writer) error {
	digestWrites.Store(true)
	if !strings.HasPrefix(path, "/v1/") || strings.Contains(path, "..") {
		return fmt.Errorf("board-call: path must start with /v1/")
	}
	if method != http.MethodGet && method != http.MethodPost && method != http.MethodPatch && method != http.MethodDelete {
		return fmt.Errorf("board-call: method must be GET, POST, PATCH or DELETE")
	}
	if method == http.MethodGet || method == http.MethodDelete {
		body = nil
	}
	r := httptest.NewRequest(method, "http://board.fennec"+path, body)
	w := httptest.NewRecorder()
	Store{Home: home, Role: "cloud"}.Handler().ServeHTTP(w, r)
	if w.Code >= 400 {
		var fault struct {
			Error string `json:"error"`
		}
		json.Unmarshal(w.Body.Bytes(), &fault)
		return fmt.Errorf("board-call: %d %s", w.Code, fault.Error)
	}
	data := w.Body.Bytes()
	if method == http.MethodGet && os.Getenv("FENNEC_BOARD_WIRE") == "br1" {
		data = boardwire.Encode(data)
	}
	_, err := out.Write(data)
	return err
}
