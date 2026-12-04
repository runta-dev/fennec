package discord

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	tChan = "1521696605835886643"
	tAtt1 = "1577923843874627594"
	tAtt2 = "1577923844222492833"
	tMsg  = "1577923844939714660"
)

func TestNormalizeAttachmentURL(t *testing.T) {
	for _, c := range []struct {
		in, want string
		ok       bool
	}{
		{"https://cdn.discordapp.com/attachments/" + tChan + "/" + tAtt1 + "/a.png?ex=1&is=2&hm=3&", "https://cdn.discordapp.com/attachments/" + tChan + "/" + tAtt1 + "/a.png?ex=1&hm=3&is=2", true},
		// A media proxy preview becomes the original.
		{"https://media.discordapp.net/attachments/" + tChan + "/" + tAtt1 + "/a.png?ex=1&is=2&hm=3&width=400&height=300&format=webp", "https://cdn.discordapp.com/attachments/" + tChan + "/" + tAtt1 + "/a.png?ex=1&hm=3&is=2", true},
		{"http://cdn.discordapp.com/attachments/" + tChan + "/" + tAtt1 + "/a.png", "", false},
		{"https://evil.example/attachments/" + tChan + "/" + tAtt1 + "/a.png", "", false},
		{"https://cdn.discordapp.com.evil.example/attachments/" + tChan + "/" + tAtt1 + "/a.png", "", false},
		{"https://cdn.discordapp.com/avatars/" + tChan + "/x.png", "", false},
		{"https://user@cdn.discordapp.com/attachments/" + tChan + "/" + tAtt1 + "/a.png", "", false},
	} {
		got, key, ok := normalizeAttachmentURL(c.in)
		if ok != c.ok || got != c.want || (ok && key != tAtt1) {
			t.Errorf("%s → %q %q %v", c.in, got, key, ok)
		}
	}
}

func TestWebAttachmentsOnePerAttachmentKeepingName(t *testing.T) {
	refs := webAttachments([]string{
		"https://media.discordapp.net/attachments/" + tChan + "/" + tAtt1 + "/Screenshot%202026.png?ex=1&width=10",
		"https://cdn.discordapp.com/attachments/" + tChan + "/" + tAtt1 + "/Screenshot%202026.png?ex=1&is=2&hm=3",
		"https://cdn.discordapp.com/attachments/" + tChan + "/" + tAtt2 + "/report.pdf?ex=1",
		"https://example.com/not-an-attachment.png",
	})
	if len(refs) != 2 || refs[0].Filename != "Screenshot 2026.png" || !strings.Contains(refs[0].URL, "hm=3") || refs[1].Filename != "report.pdf" {
		t.Fatalf("%+v", refs)
	}
}

// cdnServer serves files at their Discord paths; the client is pointed at
// it whatever host a link names.
func cdnServer(t *testing.T, files map[string][]byte) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
			t.Errorf("credentials sent to the CDN")
		}
		data, ok := files[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if strings.HasSuffix(r.URL.Path, ".png") {
			w.Header().Set("Content-Type", "image/png")
		}
		w.Write(data)
	}))
	t.Cleanup(srv.Close)
	target, _ := url.Parse(srv.URL)
	old := attachmentClient.Transport
	attachmentClient.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		r = r.Clone(r.Context())
		r.URL.Scheme, r.URL.Host = target.Scheme, target.Host
		return http.DefaultTransport.RoundTrip(r)
	})
	t.Cleanup(func() { attachmentClient.Transport = old })
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDownloadAttachmentsKeepsFilesAndNamesSkipped(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\nfake")
	big := bytes.Repeat([]byte{1}, MaxAttachmentBytes+1)
	base := "/attachments/" + tChan + "/"
	cdnServer(t, map[string][]byte{
		base + tAtt1 + "/shot.png":                        png,
		base + tAtt2 + "/notes.txt":                       []byte("hello"),
		base + "1577923844608499742/huge-but-unsized.bin": big,
	})
	link := func(id, name string) string {
		return "https://cdn.discordapp.com" + base + id + "/" + name + "?ex=1&is=2&hm=3"
	}
	dir := t.TempDir()
	got := DownloadAttachments(context.Background(), dir, tMsg, []AttachmentRef{
		{ID: tAtt1, Filename: "shot.png", URL: link(tAtt1, "shot.png")},
		{ID: tAtt2, Filename: "../notes.txt", ContentType: "text/plain; charset=utf-8", Size: 5, URL: link(tAtt2, "notes.txt")},
		{ID: "1577923844608499742", Filename: "huge-but-unsized.bin", URL: link("1577923844608499742", "huge-but-unsized.bin")},
		{ID: "1577923844608499743", Filename: "movie.mov", ContentType: "video/quicktime", Size: 30 << 20, URL: link("1577923844608499743", "movie.mov")},
		{ID: "1577923844608499744", Filename: "gone.png", URL: link("1577923844608499744", "gone.png")},
		{ID: "1577923844608499745", Filename: "elsewhere.png", URL: "https://example.com/x.png"},
	})
	if len(got) != 6 {
		t.Fatalf("%+v", got)
	}
	if got[0].Path == "" || got[0].MediaType != "image/png" || got[0].Size != int64(len(png)) || got[0].Name != "shot.png" {
		t.Fatalf("image: %+v", got[0])
	}
	if data, _ := os.ReadFile(got[0].Path); !bytes.Equal(data, png) || filepath.Dir(got[0].Path) != filepath.Join(dir, tMsg) {
		t.Fatalf("image file at %s", got[0].Path)
	}
	if info, _ := os.Stat(got[0].Path); info.Mode().Perm() != 0600 {
		t.Fatalf("mode %v", info.Mode())
	}
	if got[1].Path == "" || got[1].Name != "notes.txt" || got[1].MediaType != "text/plain" || !strings.HasPrefix(got[1].Path, dir) {
		t.Fatalf("file: %+v", got[1])
	}
	for i, want := range map[int]string{2: "larger than the 8 MB limit", 3: "larger than the 8 MB limit", 4: "expired", 5: "not a Discord CDN link"} {
		if got[i].Path != "" || !strings.Contains(got[i].Skipped, want) {
			t.Errorf("%d: %+v, want skipped %q", i, got[i], want)
		}
	}
	if got[3].Size != 30<<20 || got[3].MediaType != "video/quicktime" {
		t.Errorf("a skipped file keeps its size and type: %+v", got[3])
	}
	// No partial downloads are left behind.
	entries, _ := os.ReadDir(filepath.Join(dir, tMsg))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".part") {
			t.Errorf("left %s", e.Name())
		}
	}
}

// A DM to the bot with files: the event hands the files to the thread
// service and names them (without paths) for the agent.
func TestGatewayDMCarriesDownloadedAttachments(t *testing.T) {
	c, err := New(Config{BotToken: "x", APIBase: "http://127.0.0.1:1"})
	if err != nil {
		t.Fatal(err)
	}
	c.dmEnabled = true
	var asked []AttachmentRef
	c.fetchAttachments = func(_ context.Context, dir, id string, refs []AttachmentRef) []EventAttachment {
		asked = refs
		return []EventAttachment{
			{Path: filepath.Join(dir, id, "01-shot.png"), Name: "shot.png", MediaType: "image/png", Size: 12},
			{Name: "movie.mov", MediaType: "video/quicktime", Size: 30 << 20, Skipped: "larger than the 8 MB limit"},
		}
	}
	c.AttachmentDir = t.TempDir()
	var events []RoutineEvent
	var m gatewayMessage
	json.Unmarshal([]byte(`{"id":"`+tMsg+`","channel_id":"`+tChan+`","type":0,"content":"",
		"author":{"id":"111111111111111111","username":"guanlan"},
		"attachments":[{"id":"`+tAtt1+`","filename":"shot.png","content_type":"image/png","size":12,"url":"https://cdn.discordapp.com/attachments/`+tChan+`/`+tAtt1+`/shot.png?ex=1"},
		{"id":"`+tAtt2+`","filename":"movie.mov","content_type":"video/quicktime","size":31457280,"url":"https://cdn.discordapp.com/attachments/`+tChan+`/`+tAtt2+`/movie.mov?ex=1"}]}`), &m)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c.handle(ctx, func(ev RoutineEvent) { events = append(events, ev) }, m)
	c.stopAllTyping()
	if len(asked) != 2 || asked[0].Filename != "shot.png" || asked[1].Size != 30<<20 || asked[1].ContentType != "video/quicktime" {
		t.Fatalf("asked %+v", asked)
	}
	if len(events) != 1 {
		t.Fatalf("events %+v", events)
	}
	ev := events[0]
	if len(ev.Attachments) != 2 || ev.Attachments[0].Path == "" || ev.Attachments[1].Skipped == "" {
		t.Fatalf("event attachments %+v", ev.Attachments)
	}
	if len(ev.Data.Attachments) != 2 || ev.Data.Attachments[0].Path != "" {
		t.Fatalf("data carries paths: %+v", ev.Data.Attachments)
	}
	if !strings.Contains(ev.Fire, "[2 attachment(s)]") || !strings.Contains(ev.Detail, "- shot.png (image/png, 12 B)") ||
		!strings.Contains(ev.Detail, "- movie.mov (video/quicktime, 30.0 MB): not downloaded: larger than the 8 MB limit") ||
		strings.Contains(ev.Detail, "cdn.discordapp.com") {
		t.Fatalf("event %+v", ev)
	}
	raw, _ := json.Marshal(ev)
	if !strings.Contains(string(raw), `"attachments":[{"path":`) {
		t.Fatalf("protocol line %s", raw)
	}
}

func TestPruneAttachmentsDropsOldMessageFolders(t *testing.T) {
	dir := t.TempDir()
	old, fresh := filepath.Join(dir, "1"), filepath.Join(dir, "2")
	os.MkdirAll(old, 0700)
	os.MkdirAll(fresh, 0700)
	past := mustTime(t, "2026-11-01T00:00:00Z")
	os.Chtimes(old, past, past)
	pruneAttachments(dir, mustTime(t, "2026-12-03T00:00:00Z").Add(0))
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("old folder kept")
	}
	if _, err := os.Stat(fresh); err != nil {
		// fresh's mtime is now, far after the fixed "now": still kept.
		t.Fatal("fresh folder removed")
	}
}

func mustTime(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}
