package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"sort"
	"strings"
	"time"

	"fennec/internal/board"
)

// boardBench times the cloud board's side of the operations on a copy of
// the real board (never the live one: it posts): a send, the parked
// channel wait waking for it, the first page, an older page, the project
// list and a project's thread list.
func boardBench(args []string) error {
	fs := flag.NewFlagSet("board", flag.ExitOnError)
	home := fs.String("home", "", "home holding a COPY of .fen/board (posts are written to it)")
	project := fs.String("project", "", "project to post to (default: the longest channel)")
	out := fs.String("out", "", "results JSON to write")
	source := fs.String("source", "", "board source commit")
	count := fs.Int("count", 20, "samples per operation")
	fs.Parse(args)
	if *home == "" || *out == "" {
		return fmt.Errorf("-home and -out are required")
	}
	s := board.Store{Home: *home}
	h := s.Handler()
	serve := func(method, path, body string) (int, []byte, float64) {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Host = "board.fennec"
		w := httptest.NewRecorder()
		start := time.Now()
		h.ServeHTTP(w, r)
		return w.Code, w.Body.Bytes(), float64(time.Since(start).Microseconds()) / 1000
	}
	if *project == "" {
		_, raw, _ := serve("GET", "/v1/projects", "")
		var projects []struct {
			ID      string `json:"id"`
			Deleted bool   `json:"deleted"`
		}
		json.Unmarshal(raw, &projects)
		most := -1
		for _, p := range projects {
			c, err := s.Main(p.ID)
			if !p.Deleted && err == nil && len(c.Messages) > most {
				most, *project = len(c.Messages), p.ID
			}
		}
	}
	if *project == "" {
		return fmt.Errorf("no project in %s", *home)
	}
	base := "/v1/projects/" + *project
	samples := map[string][]float64{}
	for i := 0; i < *count; i++ {
		c, err := s.Main(*project)
		if err != nil {
			return err
		}
		woke := make(chan time.Time, 1)
		go func() {
			serve("GET", fmt.Sprintf("%s/main/bare/wait/%s/after/%d", base, c.Stamp(), max(c.Next-1, 0)), "")
			woke <- time.Now()
		}()
		time.Sleep(20 * time.Millisecond)
		code, raw, ms := serve("POST", base+"/main/messages", `{"author":"perf-guard","body":"perf-guard send sample"}`)
		posted := time.Now()
		if code != http.StatusOK {
			return fmt.Errorf("post: %d %s", code, raw)
		}
		samples["board.post_message_ms"] = append(samples["board.post_message_ms"], ms)
		select {
		case at := <-woke:
			samples["board.wait_wakes_ms"] = append(samples["board.wait_wakes_ms"], float64(max(0, at.Sub(posted)).Microseconds())/1000)
		case <-time.After(5 * time.Second):
			return fmt.Errorf("the parked channel wait never woke")
		}
		_, page, ms := serve("GET", base+"/main/bare/last/30", "")
		samples["board.channel_page_ms"] = append(samples["board.channel_page_ms"], ms)
		var first struct {
			Messages []struct {
				ID int `json:"id"`
			} `json:"messages"`
		}
		json.Unmarshal(page, &first)
		if len(first.Messages) > 0 {
			_, _, ms = serve("GET", fmt.Sprintf("%s/main/bare/before/%d/last/30", base, first.Messages[0].ID), "")
			samples["board.older_page_ms"] = append(samples["board.older_page_ms"], ms)
		}
		_, _, ms = serve("GET", "/v1/projects", "")
		samples["board.project_list_ms"] = append(samples["board.project_list_ms"], ms)
		_, _, ms = serve("GET", base+"/requests", "")
		samples["board.thread_list_ms"] = append(samples["board.thread_list_ms"], ms)
	}
	host, _ := os.Hostname()
	return writeMetrics(*out, "board", *source, host, samples, map[string]any{"project": *project})
}

// macProbe times the send path from the person's Mac to the cloud board
// exactly as Desktop sends: a `board.local.call` on the daemon's control
// socket (~/.config/fennec/ipc/control.sock, with the board scope), which
// forwards channel writes over the resident stream. It POSTs to a project
// that does not exist (the board answers 404 without storing anything or
// waking an agent) and reads the channel head.
func macProbe(args []string) error {
	fs := flag.NewFlagSet("mac", flag.ExitOnError)
	alias := fs.String("ssh", "", "ssh alias of the Mac")
	project := fs.String("project", "", "a real project for the head read")
	out := fs.String("out", "", "results JSON to write")
	count := fs.Int("count", 10, "samples per operation")
	fs.Parse(args)
	if *alias == "" || *out == "" || *project == "" {
		return fmt.Errorf("-ssh, -project and -out are required")
	}
	script := fmt.Sprintf(`use strict; use IO::Socket::UNIX; use Time::HiRes qw(time sleep);
my $home = $ENV{HOME};
open(my $f, "<", "$home/.config/fennec/board-scope.json") or die "no board scope";
my $scope = do { local $/; <$f> } =~ /"namespace"\s*:\s*"([0-9a-f]+)"/ ? $1 : "";
sub call { my ($method, $path, $body) = @_;
  my $s = IO::Socket::UNIX->new(Peer => "$home/.config/fennec/ipc/control.sock") or return "connect";
  my $id = "perf-guard-" . int(time * 1e6);
  my $b = defined $body ? $body : "null";
  print $s qq({"version":1,"id":"$id","method":"board.local.call","params":{"method":"$method","path":"$path","body":$b,"scope":"$scope"}}\n);
  my $reply = <$s>; close $s;
  return $reply =~ /"error"\s*:\s*\{[^}]*"code"\s*:\s*"([a-z_]+)"/ ? $1 : ($reply =~ /"result"/ ? "ok" : "bad");
}
for my $i (1..%d) {
  my $a = time; my $p = call("POST", "/v1/projects/perf-guard-probe-000000/main/messages", '{"author":"perf-guard","body":"probe"}');
  my $b = time; my $h = call("GET", "/v1/projects/%s/main/head");
  my $c = time; printf "%%.6f %%.6f %%.6f %%s %%s\n", $a, $b, $c, $p, $h; sleep 1;
}`, *count, *project)
	cmd := exec.Command("ssh", "-o", "ConnectTimeout=15", *alias, "perl")
	cmd.Stdin = strings.NewReader(script)
	raw, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("mac probe: %v", err)
	}
	samples := map[string][]float64{}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var a, b, c float64
		var post, head string
		if n, _ := fmt.Sscanf(line, "%f %f %f %s %s", &a, &b, &c, &post, &head); n != 5 {
			continue
		}
		// The probe project does not exist: not_found is the board's answer.
		if post == "not_found" {
			samples["mac.send_round_trip_ms"] = append(samples["mac.send_round_trip_ms"], (b-a)*1000)
		}
		if head == "ok" {
			samples["mac.channel_head_ms"] = append(samples["mac.channel_head_ms"], (c-b)*1000)
		}
	}
	if len(samples) == 0 {
		return fmt.Errorf("mac probe: no samples in %q", raw)
	}
	return writeMetrics(*out, "mac", "", *alias, samples, map[string]any{
		"boundary": "board.local.call on the Mac's control socket, as Desktop sends: daemon, resident stream to the cloud board and back",
	})
}

func writeMetrics(out, kind, source, host string, samples map[string][]float64, extra map[string]any) error {
	metrics := map[string]any{}
	for name, values := range samples {
		sort.Float64s(values)
		metrics[name] = map[string]any{"n": len(values), "median": median(values), "worst": values[len(values)-1], "values": values}
		fmt.Printf("%s median %.1f worst %.1f (n=%d)\n", name, median(values), values[len(values)-1], len(values))
	}
	report := map[string]any{"kind": kind, "source": source, "host": host, "at": time.Now().UTC().Format(time.RFC3339), "metrics": metrics}
	for k, v := range extra {
		report[k] = v
	}
	raw, _ := json.MarshalIndent(report, "", "  ")
	return os.WriteFile(out, append(raw, '\n'), 0600)
}

func median(sorted []float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	return (sorted[(len(sorted)-1)/2] + sorted[len(sorted)/2]) / 2
}
