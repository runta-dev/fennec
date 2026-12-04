package owner

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"fennec/internal/board"
)

// TestLatencyBenchLive (FEN-485, #858) compares how fast the owner agent
// answers on each model, through the real link: Runner.answer on a scratch
// copy of the generated bench board, the real Magpie, the model pinned.
// FENNEC_LATENCY_BENCH_LIVE=1; see scripts/owner-latency-bench.sh.
//
// A round gives every model the same three messages (a plain question, a
// tool task that files a thread, a thread lookup), in a rotated order of
// models and tasks: the first message of a round starts a fresh
// conversation (cold), the next two come FENNEC_LATENCY_BENCH_GAP later and
// may go on in it (warm; FEN-420 decides as in production). Each round
// also times a minimal call per model (ping: what the provider and its
// wrapping cost without our prompt) and replays the round's first real
// request with streaming (time to first token: the owner agent's own calls
// don't stream, so it can't be read from them).
//
// What the person sees: "reply" is from their post to the owner agent's
// first post in the channel (its answer: tools run before it). "run" is to
// the run's end. Every model call goes through a recording proxy, so the
// model's share and the runner's own overhead are told apart.
func TestLatencyBenchLive(t *testing.T) {
	if os.Getenv("FENNEC_LATENCY_BENCH_LIVE") == "" {
		t.Skip("set FENNEC_LATENCY_BENCH_LIVE=1 to call the real Magpie")
	}
	models := []string{"cursor/grok-4.7@256k", CodexModel, ClaudeModel}
	if v := os.Getenv("FENNEC_LATENCY_BENCH_MODELS"); v != "" {
		models = strings.Split(v, ",")
	}
	rounds, gap := 6, 15*time.Second
	fmt.Sscan(os.Getenv("FENNEC_LATENCY_BENCH_ROUNDS"), &rounds)
	if d, err := time.ParseDuration(os.Getenv("FENNEC_LATENCY_BENCH_GAP")); err == nil {
		gap = d
	}
	tasks := []struct{ name, text string }{
		{"plain", "What is waiting for my review right now? Two lines at most."},
		{"tool", "File a thread: the sidebar jumps to the top when a new thread arrives. It should keep its scroll position."},
		{"lookup", "Remind me what FB-215 is about. Short answer please."},
	}
	eventSettle = 0
	template := t.TempDir()
	benchBoard(t, template, 1)

	rec := newCallRecorder(t)
	var out []latencySample
	write := func(s latencySample) {
		out = append(out, s)
		t.Logf("%s", s)
		if path := os.Getenv("FENNEC_LATENCY_BENCH_JSONL"); path != "" {
			f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
			if err == nil {
				json.NewEncoder(f).Encode(s)
				f.Close()
			}
		}
	}
	for round := 0; round < rounds; round++ {
		order := slices.Clone(models)
		for i := range order {
			order[i] = models[(i+round)%len(models)]
		}
		for _, model := range order {
			home := t.TempDir()
			copyTree(t, template, home)
			s := board.Store{Home: home, Role: "cloud"}
			ps, _ := s.Projects()
			p := ps[0]
			m := rec.magpie(model)
			r := Runner{Store: s, Magpie: m, sessions: newSessionStore(), boards: &boardCache{}, Agenda: AgendaConfig{Off: true}}
			var first []byte
			for i := 0; i < len(tasks); i++ {
				if i > 0 {
					time.Sleep(gap)
				}
				task := tasks[(round+i)%len(tasks)]
				phase := "warm"
				if i == 0 {
					phase = "cold"
				}
				label := fmt.Sprintf("r%d %s %s", round, model, task.name)
				sample := latencySample{Round: round, Model: model, Phase: phase, Task: task.name}
				rec.start(label)
				runs := len(readUsage(t, s, p.ID))
				posted, err := s.PostMain(p.ID, "jordanlee", task.text, false)
				if err != nil {
					t.Fatal(err)
				}
				c, _ := s.Main(p.ID)
				began := time.Now()
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
				err = r.answer(ctx, p.ID, c, time.Now())
				cancel()
				sample.Run = time.Since(began).Seconds()
				calls := rec.stop()
				if err != nil {
					sample.Err = oneLine(err.Error(), 200)
				}
				after, _ := s.Main(p.ID)
				for _, msg := range after.Messages {
					if msg.Agent && msg.ID > posted.ID {
						sample.Posts++
						at := msg.At.Sub(posted.At).Seconds()
						if sample.Reply == 0 {
							sample.Reply = at
						}
						sample.Final = at
					}
				}
				if sample.Posts == 0 && sample.Err == "" {
					sample.Err = "no post"
				}
				if recs := readUsage(t, s, p.ID); len(recs) > runs {
					sample.Reused = recs[len(recs)-1].Reused
				}
				for j, call := range calls {
					if j == 0 {
						sample.Overhead = call.Start.Sub(began).Seconds() * 1000
						if i == 0 {
							first = call.Body
						}
					}
					sample.Calls++
					sample.ModelTime += call.Dur
					sample.ToolCalls += call.Tools
					sample.OutChars += call.OutChars
					sample.Prompt += call.Prompt
					sample.Completion += call.Completion
					if call.Status != http.StatusOK && sample.Err == "" {
						sample.Err = fmt.Sprintf("HTTP %d", call.Status)
					}
				}
				write(sample)
			}
			// The provider's floor: a tiny call without our prompt or tools.
			ping := latencySample{Round: round, Model: model, Phase: "ping", Task: "ping"}
			ping.Run, _, _, ping.Err = streamCall(model, pingBody(model), false)
			write(ping)
			// Time to first token, on the round's first real request.
			if first != nil {
				tt := latencySample{Round: round, Model: model, Phase: "ttft", Task: "first request"}
				tt.Run, tt.FirstDelta, tt.FirstAnswer, tt.Err = streamCall(model, first, true)
				write(tt)
			}
		}
	}
	report := latencyReport(out, models, rounds, gap)
	fmt.Println(report)
	if path := os.Getenv("FENNEC_LATENCY_BENCH_OUT"); path != "" {
		os.WriteFile(path, []byte(report), 0o644)
	}
}

// latencySample is one measured message (or ping, or first-token replay);
// times in seconds, Overhead in milliseconds.
type latencySample struct {
	Round       int     `json:"round"`
	Model       string  `json:"model"`
	Phase       string  `json:"phase"` // cold, warm, ping, ttft
	Task        string  `json:"task"`
	Reply       float64 `json:"reply_s,omitempty"` // post → the owner agent's first post
	Final       float64 `json:"final_s,omitempty"` // post → its last post
	Run         float64 `json:"run_s"`             // the run (or call) end to end
	ModelTime   float64 `json:"model_s,omitempty"` // time inside model calls
	Overhead    float64 `json:"overhead_ms,omitempty"`
	FirstDelta  float64 `json:"first_delta_s,omitempty"`  // first streamed token of any kind
	FirstAnswer float64 `json:"first_answer_s,omitempty"` // first text or tool call token
	Calls       int     `json:"calls,omitempty"`
	ToolCalls   int     `json:"tool_calls,omitempty"`
	Posts       int     `json:"posts,omitempty"`
	Reused      bool    `json:"reused,omitempty"`
	OutChars    int     `json:"out_chars,omitempty"` // answer text, tool arguments and reasoning
	Prompt      int     `json:"prompt_tokens,omitempty"`
	Completion  int     `json:"completion_tokens,omitempty"`
	Err         string  `json:"err,omitempty"`
}

func (s latencySample) String() string {
	return fmt.Sprintf("r%d %-24s %-5s %-6s reply %.2fs final %.2fs run %.2fs model %.2fs ttft %.2f/%.2fs calls %d tools %d posts %d reused %v overhead %.1fms out %dch %s",
		s.Round, s.Model, s.Phase, s.Task, s.Reply, s.Final, s.Run, s.ModelTime, s.FirstDelta, s.FirstAnswer, s.Calls, s.ToolCalls, s.Posts, s.Reused, s.Overhead, s.OutChars, s.Err)
}

// recordedCall is one model call seen by the proxy.
type recordedCall struct {
	Start      time.Time
	Dur        float64
	Status     int
	Body       []byte
	Tools      int
	OutChars   int
	Prompt     int
	Completion int
}

// callRecorder is a proxy in front of the real Magpie that times every
// call of the message being measured. Calls still go to Magpie only.
type callRecorder struct {
	addr  string
	mu    sync.Mutex
	label string
	calls []recordedCall
}

func newCallRecorder(t *testing.T) *callRecorder {
	c := &callRecorder{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		req, _ := http.NewRequestWithContext(r.Context(), r.Method, "http://"+magpieAddr+r.URL.Path, bytes.NewReader(body))
		req.Header = r.Header.Clone()
		start := time.Now()
		resp, err := http.DefaultTransport.RoundTrip(req)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		dur := time.Since(start).Seconds()
		if r.URL.Path == "/v1/chat/completions" {
			call := recordedCall{Start: start, Dur: dur, Status: resp.StatusCode, Body: body}
			var a struct {
				Usage   *chatUsage `json:"usage"`
				Choices []struct {
					Message struct {
						Content   *string    `json:"content"`
						Reasoning string     `json:"reasoning_content"`
						ToolCalls []toolCall `json:"tool_calls"`
					} `json:"message"`
				} `json:"choices"`
			}
			json.Unmarshal(data, &a)
			for _, ch := range a.Choices {
				call.Tools += len(ch.Message.ToolCalls)
				if ch.Message.Content != nil {
					call.OutChars += len([]rune(*ch.Message.Content))
				}
				call.OutChars += len([]rune(ch.Message.Reasoning))
				for _, tc := range ch.Message.ToolCalls {
					call.OutChars += len([]rune(tc.Function.Arguments))
				}
			}
			if a.Usage != nil {
				call.Prompt, call.Completion = a.Usage.Prompt, a.Usage.Completion
			}
			c.mu.Lock()
			if c.label != "" {
				c.calls = append(c.calls, call)
			}
			c.mu.Unlock()
		}
		for k, v := range resp.Header {
			w.Header()[k] = v
		}
		w.WriteHeader(resp.StatusCode)
		w.Write(data)
	}))
	t.Cleanup(srv.Close)
	c.addr = srv.Listener.Addr().String()
	return c
}

func (c *callRecorder) start(label string) {
	c.mu.Lock()
	c.label, c.calls = label, nil
	c.mu.Unlock()
}

func (c *callRecorder) stop() []recordedCall {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.calls
	c.label, c.calls = "", nil
	return out
}

// magpie is the production client pinned to one model, dialing the proxy.
func (c *callRecorder) magpie(model string) *Magpie {
	m := NewMagpie()
	m.models, m.model = []string{model}, model
	m.client = magpieClient(func(ctx context.Context, network, a string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, c.addr)
	})
	return m
}

func pingBody(model string) []byte {
	b, _ := json.Marshal(map[string]any{"model": model, "max_tokens": 200,
		"messages": []map[string]any{{"role": "user", "content": "Reply with the single word: ok"}}})
	return b
}

// streamCall sends a chat completion straight to Magpie; with stream it
// asks for a stream and times the first delta of any kind (reasoning too)
// and the first one of answer text or a tool call.
func streamCall(model string, body []byte, stream bool) (total, firstDelta, firstAnswer float64, errText string) {
	var req map[string]any
	if json.Unmarshal(body, &req) != nil {
		return 0, 0, 0, "bad body"
	}
	req["model"] = model
	if stream {
		req["stream"] = true
		req["stream_options"] = map[string]any{"include_usage": true}
	}
	data, _ := json.Marshal(req)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	hr, _ := http.NewRequestWithContext(ctx, "POST", MagpieURL+"/chat/completions", bytes.NewReader(data))
	hr.Header.Set("Content-Type", "application/json")
	hr.Header.Set("Authorization", "Bearer magpie")
	hr.Header.Set("X-Magpie-Session", "fennec-bench/latency/"+strconv.FormatInt(time.Now().UnixNano(), 36))
	start := time.Now()
	resp, err := http.DefaultClient.Do(hr)
	if err != nil {
		return time.Since(start).Seconds(), 0, 0, oneLine(err.Error(), 200)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		return time.Since(start).Seconds(), 0, 0, fmt.Sprintf("HTTP %d %s", resp.StatusCode, oneLine(string(b), 160))
	}
	if !stream {
		io.Copy(io.Discard, resp.Body)
		return time.Since(start).Seconds(), 0, 0, ""
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 1<<20), 8<<20)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "[DONE]" {
			break
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content   string            `json:"content"`
					Reasoning string            `json:"reasoning_content"`
					ToolCalls []json.RawMessage `json:"tool_calls"`
				} `json:"delta"`
			} `json:"choices"`
		}
		json.Unmarshal([]byte(payload), &chunk)
		for _, ch := range chunk.Choices {
			at := time.Since(start).Seconds()
			if firstDelta == 0 && (ch.Delta.Content != "" || ch.Delta.Reasoning != "" || len(ch.Delta.ToolCalls) > 0) {
				firstDelta = at
			}
			if firstAnswer == 0 && (ch.Delta.Content != "" || len(ch.Delta.ToolCalls) > 0) {
				firstAnswer = at
			}
		}
	}
	return time.Since(start).Seconds(), firstDelta, firstAnswer, ""
}

// stats are n, mean, median and p95 (nearest rank) of xs.
func stats(xs []float64) (n int, mean, median, p95 float64) {
	if len(xs) == 0 {
		return 0, math.NaN(), math.NaN(), math.NaN()
	}
	s := slices.Clone(xs)
	sort.Float64s(s)
	sum := 0.0
	for _, x := range s {
		sum += x
	}
	rank := func(q float64) float64 { return s[max(0, int(math.Ceil(q*float64(len(s))))-1)] }
	return len(s), sum / float64(len(s)), rank(0.5), rank(0.95)
}

func latencyReport(samples []latencySample, models []string, rounds int, gap time.Duration) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Owner agent latency, real Magpie (%s)\n\n%d rounds, models and tasks rotated each round; warm messages %s after the previous run ended.\n",
		time.Now().UTC().Format("2006-01-02 15:04 UTC"), rounds, gap)
	pick := func(model, phase string, f func(latencySample) float64) (vals []float64, fails int) {
		for _, s := range samples {
			if s.Model != model || s.Phase != phase {
				continue
			}
			if s.Err != "" {
				fails++
				continue
			}
			if v := f(s); v > 0 {
				vals = append(vals, v)
			}
		}
		return
	}
	row := func(label string, vals []float64, fails int) string {
		n, mean, med, p95 := stats(vals)
		return fmt.Sprintf("| %s | %d | %d | %.2f | %.2f | %.2f |\n", label, n, fails, mean, med, p95)
	}
	b.WriteString("\n## What the person waits for: their post → the owner agent's answer (s)\n\nIncludes every model call and tool before the post (thread_search, thread, thread_read run in process).\n\n| model · phase | n | failed | mean | median | p95 |\n|---|---:|---:|---:|---:|---:|\n")
	for _, phase := range []string{"cold", "warm"} {
		for _, m := range models {
			v, f := pick(m, phase, func(s latencySample) float64 { return s.Reply })
			b.WriteString(row(m+" · "+phase, v, f))
		}
	}
	b.WriteString("\n## Where the time goes (medians over cold and warm)\n\n| model | run end (s) | in model calls (s) | outside them (s) | calls/msg | tool calls/msg | out chars/msg | reused (warm) | first request sent after (ms) | posts/msg |\n|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, m := range models {
		var run, model, outside, calls, tools, chars, over, posts []float64
		reused, warm := 0, 0
		for _, s := range samples {
			if s.Model != m || (s.Phase != "cold" && s.Phase != "warm") || s.Err != "" {
				continue
			}
			run = append(run, s.Run)
			model = append(model, s.ModelTime)
			outside = append(outside, s.Run-s.ModelTime)
			calls = append(calls, float64(s.Calls))
			tools = append(tools, float64(s.ToolCalls))
			chars = append(chars, float64(s.OutChars))
			over = append(over, s.Overhead)
			posts = append(posts, float64(s.Posts))
			if s.Phase == "warm" {
				warm++
				if s.Reused {
					reused++
				}
			}
		}
		med := func(x []float64) float64 { _, _, v, _ := stats(x); return v }
		mean := func(x []float64) float64 { _, v, _, _ := stats(x); return v }
		fmt.Fprintf(&b, "| %s | %.2f | %.2f | %.2f | %.1f | %.1f | %.0f | %d/%d | %.1f | %.2f |\n", m, med(run), med(model), med(outside), mean(calls), mean(tools), med(chars), reused, warm, med(over), mean(posts))
	}
	b.WriteString("\n## Per task: answer time, median (s)\n\n| model | plain cold | plain warm | tool cold | tool warm | lookup cold | lookup warm |\n|---|---:|---:|---:|---:|---:|---:|\n")
	for _, m := range models {
		fmt.Fprintf(&b, "| %s |", m)
		for _, task := range []string{"plain", "tool", "lookup"} {
			for _, phase := range []string{"cold", "warm"} {
				var v []float64
				for _, s := range samples {
					if s.Model == m && s.Task == task && s.Phase == phase && s.Err == "" {
						v = append(v, s.Reply)
					}
				}
				n, _, med, _ := stats(v)
				if n == 0 {
					b.WriteString(" – |")
				} else {
					fmt.Fprintf(&b, " %.2f (%d) |", med, n)
				}
			}
		}
		b.WriteString("\n")
	}
	b.WriteString("\n## Provider floor and first token (s)\n\nping: one tiny call, no prompt or tools. First token: the round's first real request replayed with streaming (the owner agent's calls don't stream); \"any\" counts reasoning, \"answer\" is the first text or tool call.\n\n| model | ping n | ping median | ping p95 | first token any (median) | first token answer (median) | streamed call total (median) | failed |\n|---|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, m := range models {
		pv, pf := pick(m, "ping", func(s latencySample) float64 { return s.Run })
		dv, df := pick(m, "ttft", func(s latencySample) float64 { return s.FirstDelta })
		av, _ := pick(m, "ttft", func(s latencySample) float64 { return s.FirstAnswer })
		tv, _ := pick(m, "ttft", func(s latencySample) float64 { return s.Run })
		n, _, pmed, pp95 := stats(pv)
		_, _, dmed, _ := stats(dv)
		_, _, amed, _ := stats(av)
		_, _, tmed, _ := stats(tv)
		fmt.Fprintf(&b, "| %s | %d | %.2f | %.2f | %.2f | %.2f | %.2f | %d |\n", m, n, pmed, pp95, dmed, amed, tmed, pf+df)
	}
	var errs []string
	for _, s := range samples {
		if s.Err != "" {
			errs = append(errs, fmt.Sprintf("- r%d %s %s %s: %s", s.Round, s.Model, s.Phase, s.Task, s.Err))
		}
	}
	if len(errs) > 0 {
		b.WriteString("\n## Failures\n\n" + strings.Join(errs, "\n") + "\n")
	}
	return b.String()
}
