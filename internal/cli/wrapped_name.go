package cli

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode"

	"fennec/internal/wrapped"
	"fennec/internal/wrapped/render"
)

// coverNameWait is how long a run waits for the name typed on the cover
// before it goes on with no name.
const coverNameWait = 2 * time.Minute

// coverNameRunes caps the typed name, like the field's maxlength.
const coverNameRunes = 60

// coverNameWaitLine is what the terminal shows while the cover is open.
const coverNameWaitLine = "Opened the cover in your browser. Type your name there if you like (it stays on this device) and press the button. Your Wrapped opens in a new tab when it is ready."

// coverNameLabel is the desktop stage label while the cover is open.
const coverNameLabel = "Waiting for your name on the cover…"

// coverNameHandoff is the real wrappedIO.coverName.
func coverNameHandoff(r wrapped.Report, open func(string) error) string {
	return serveCoverName(r, open, coverNameWait)
}

// serveCoverName serves the cover once on a random 127.0.0.1 port under a
// random path, opens it with open and returns the name posted from it, or
// "" when the cover cannot be served or opened, the name is blank, or wait
// passes. Only a same-origin POST with the exact Host and Origin counts. The
// server is closed before it returns; the name is never logged.
func serveCoverName(r wrapped.Report, open func(string) error, wait time.Duration) string {
	page, err := render.CoverHandoffPage(r)
	if err != nil {
		return ""
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return ""
	}
	token := make([]byte, 16)
	if _, err := rand.Read(token); err != nil {
		ln.Close()
		return ""
	}
	h := &coverNameServer{
		host: ln.Addr().String(), path: "/c/" + hex.EncodeToString(token) + "/",
		page: page, got: make(chan string, 1),
	}
	h.origin = "http://" + h.host
	srv := &http.Server{
		Handler: h, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second,
		WriteTimeout: 10 * time.Second, MaxHeaderBytes: 8 << 10,
		ErrorLog: log.New(io.Discard, "", 0),
	}
	go srv.Serve(ln)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if srv.Shutdown(ctx) != nil {
			srv.Close()
		}
	}()
	if err := open(h.origin + h.path); err != nil {
		return ""
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case name := <-h.got:
		return name
	case <-timer.C:
		return ""
	}
}

type coverNameServer struct {
	host, origin, path string
	page               []byte
	once               sync.Once
	got                chan string
}

func (h *coverNameServer) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	hdr := w.Header()
	hdr.Set("Cache-Control", "no-store")
	hdr.Set("X-Content-Type-Options", "nosniff")
	hdr.Set("Referrer-Policy", "no-referrer")
	hdr.Set("X-Frame-Options", "DENY")
	hdr.Set("Cross-Origin-Resource-Policy", "same-origin")
	if req.Host != h.host {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	switch {
	case req.URL.Path == h.path && (req.Method == http.MethodGet || req.Method == http.MethodHead):
		hdr.Set("Content-Security-Policy", "default-src 'none'; img-src data:; font-src data:; style-src 'unsafe-inline'; script-src 'unsafe-inline'; connect-src 'self'; form-action 'none'; base-uri 'none'; frame-ancestors 'none'")
		hdr.Set("Content-Type", "text/html; charset=utf-8")
		w.Write(h.page)
	case req.URL.Path == h.path+"name" && req.Method == http.MethodPost:
		if req.Header.Get("Origin") != h.origin {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if site := req.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if mt, _, err := mime.ParseMediaType(req.Header.Get("Content-Type")); err != nil || mt != "application/json" {
			http.Error(w, "unsupported", http.StatusUnsupportedMediaType)
			return
		}
		var body struct {
			Name string `json:"name"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, req.Body, 4<<10)).Decode(&body); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		name := cleanCoverName(body.Name)
		h.once.Do(func() { h.got <- name })
		w.WriteHeader(http.StatusNoContent)
	default:
		http.NotFound(w, req)
	}
}

// cleanCoverName keeps printable text, folds runs of space to one and caps
// the length; blank stays "".
func cleanCoverName(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > coverNameRunes {
		s = strings.TrimSpace(string(r[:coverNameRunes]))
	}
	return s
}
