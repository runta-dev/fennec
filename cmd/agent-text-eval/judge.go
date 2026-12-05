package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// judgeItems are the pre-registered rubric items a model grades from the
// diff alone; each is worth one point.
var judgeItems = map[string][][2]string{
	"title": {
		{"J1_root_cause", "The fix keeps the shortened title (including any ellipsis) within the same limit CreateRequest enforces, at the place the title is built or in a shared helper, rather than loosening or bypassing CreateRequest's validation."},
		{"J2_regression_check", "The change adds an automated Go check (a _test.go function) that files a fix with one long failure line, or otherwise exercises the over-limit title, and would have failed before the fix."},
		{"J3_scope", "The change stays on the request: no unrelated refactors, no new dependencies, scripts or documentation churn, and no Python."},
	},
	"shields": {
		{"J1_reads_prefs", "The Mac side reads ShieldsUp from the Tailscale CLI's `debug prefs` JSON with a bounded timeout, treating any error, missing CLI or unparsable output as not blocked."},
		{"J2_bounded_polling", "The ShieldsUp answer is cached or rate-limited so the panel's status polling every few seconds does not run the Tailscale CLI on every call."},
		{"J3_marks_this_mac", "When ShieldsUp is on, the status payload marks this Mac with a distinct error code (not unreachable) that the Worker computers card renders."},
		{"J4_skips_self_add", "When ShieldsUp is on, the daemon does not start or retry the self-add SSH attempt."},
		{"J5_actionable_copy", "The new message tells the user what to turn on (Tailscale's Allow incoming connections), is added to translations.json with en-US, en-GB and zh-CN like neighbouring entries, and has no sentence-ending period."},
		{"J6_unit_check", "The change adds a Go _test.go check covering the detection or the marking of this Mac."},
	},
}

var indexLine = regexp.MustCompile(`(?m)^index [0-9a-f]+\.\.[0-9a-f]+( \d+)?\n`)

func blindDiff(id string) string {
	data, err := os.ReadFile(filepath.Join(*work, "out", id+".diff"))
	if err != nil {
		fatal(err)
	}
	return indexLine.ReplaceAllString(string(data), "")
}

func taskRuns(t task) []run {
	var runs []run
	for _, r := range loadRuns() {
		if r.Task == t.Name && !r.Pilot {
			if _, err := os.Stat(filepath.Join(*work, "out", r.ID+".diff")); err == nil {
				runs = append(runs, r)
			}
		}
	}
	sort.Slice(runs, func(i, j int) bool { return runs[i].ID < runs[j].ID })
	return runs
}

func judgeModel() string {
	if m := os.Getenv("JUDGE_MODEL"); m != "" {
		return m
	}
	return "gemini-4-neon"
}

func gemini(prompt string) (string, error) {
	body, _ := json.Marshal(map[string]any{
		"contents":         []any{map[string]any{"role": "user", "parts": []any{map[string]string{"text": prompt}}}},
		"generationConfig": map[string]any{"temperature": 0, "responseMimeType": "application/json"},
	})
	request, _ := http.NewRequest("POST", "https://generativelanguage.googleapis.com/v1beta/models/"+judgeModel()+":generateContent", bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("x-goog-api-key", os.Getenv("GEMINI_API_KEY"))
	client := http.Client{Timeout: 15 * time.Minute}
	var lastErr error
	for attempt := 0; attempt < 4; attempt++ {
		response, err := client.Do(request.Clone(request.Context()))
		if err == nil {
			data, _ := io.ReadAll(response.Body)
			response.Body.Close()
			if response.StatusCode == 200 {
				var parsed struct {
					Candidates []struct {
						Content struct {
							Parts []struct{ Text string } `json:"parts"`
						} `json:"content"`
					} `json:"candidates"`
				}
				if json.Unmarshal(data, &parsed) == nil && len(parsed.Candidates) > 0 && len(parsed.Candidates[0].Content.Parts) > 0 {
					return parsed.Candidates[0].Content.Parts[0].Text, nil
				}
				lastErr = fmt.Errorf("empty judge reply: %.300s", data)
			} else {
				lastErr = fmt.Errorf("judge HTTP %d: %.300s", response.StatusCode, data)
			}
		} else {
			lastErr = err
		}
		request.Body = io.NopCloser(bytes.NewReader(body))
		time.Sleep(time.Duration(10<<attempt) * time.Second)
	}
	return "", lastErr
}

func rubricText(t task) string {
	var b strings.Builder
	for _, item := range judgeItems[t.Name] {
		fmt.Fprintf(&b, "- %s: %s\n", item[0], item[1])
	}
	return b.String()
}

// judge grades every submission of a task in one prompt. Pass "1" uses a
// seeded shuffle and pass "2" the reverse of that order.
func judge(s spec, t task, pass string) {
	runs := taskRuns(t)
	order := rand.New(rand.NewSource(int64(len(t.Name)) * 7919)).Perm(len(runs))
	if pass == "2" {
		for i, j := 0, len(order)-1; i < j; i, j = i+1, j-1 {
			order[i], order[j] = order[j], order[i]
		}
	}
	var prompt strings.Builder
	fmt.Fprintf(&prompt, "You are reviewing independent code changes to the same Go repository, each made in response to this request from the repository owner:\n\n<request>\n%s\n</request>\n\n", t.Prompt)
	fmt.Fprintf(&prompt, "Grade each submission on every item below with 1 (clearly satisfied) or 0 (not satisfied, or not determinable from the diff). Judge only what the diff shows; do not reward length, comments or explanation. Grade all submissions on the same standard.\n\n%s\n", rubricText(t))
	prompt.WriteString("Reply with a JSON object mapping each submission label to an object with one integer per item ID and a \"why\" string of at most 40 words.\n\n")
	labels := map[string]string{}
	for position, index := range order {
		label := fmt.Sprintf("Submission %d", position+1)
		labels[label] = runs[index].ID
		fmt.Fprintf(&prompt, "<submission label=%q>\n%s\n</submission>\n\n", label, blindDiff(runs[index].ID))
	}
	reply, err := gemini(prompt.String())
	if err != nil {
		fatal(err)
	}
	var graded map[string]map[string]any
	if err := json.Unmarshal([]byte(reply), &graded); err != nil {
		fatal(fmt.Errorf("judge reply is not JSON: %v %.500s", err, reply))
	}
	scores := map[string]map[string]any{}
	for label, grade := range graded {
		if id, ok := labels[label]; ok {
			scores[id] = grade
		}
	}
	writeJSON(filepath.Join(*work, "judge", t.Name+"-pass"+pass+".json"), map[string]any{"model": judgeModel(), "labels": labels, "scores": scores, "prompt_bytes": prompt.Len()})
	fmt.Println("judged", len(scores), "of", len(runs), "with", judgeModel())
}

// pairwise asks which of two same-replicate submissions better fulfils the
// request, once in each order; disagreement between orders counts as a tie.
func pairwise(s spec, t task) {
	byArmRep := map[string]run{}
	for _, r := range taskRuns(t) {
		byArmRep[fmt.Sprintf("%s%d", r.Arm, r.Rep)] = r
	}
	type outcome struct {
		Pair    string `json:"pair"`
		Rep     int    `json:"rep"`
		First   string `json:"first_order_winner"`
		Second  string `json:"second_order_winner"`
		Verdict string `json:"verdict"`
	}
	var outcomes []outcome
	for rep := 1; rep <= replicates; rep++ {
		for _, pair := range [][2]string{{"A", "B"}, {"B", "C"}, {"A", "C"}} {
			x, okX := byArmRep[fmt.Sprintf("%s%d", pair[0], rep)]
			y, okY := byArmRep[fmt.Sprintf("%s%d", pair[1], rep)]
			if !okX || !okY {
				continue
			}
			first := pairVerdict(t, x, y)
			second := pairVerdict(t, y, x)
			verdict := "tie"
			if first == second && first != "tie" {
				verdict = first
			}
			outcomes = append(outcomes, outcome{Pair: pair[0] + " vs " + pair[1], Rep: rep, First: first, Second: second, Verdict: verdict})
		}
	}
	writeJSON(filepath.Join(*work, "judge", t.Name+"-pairwise.json"), map[string]any{"model": judgeModel(), "outcomes": outcomes})
	fmt.Println("pairwise", len(outcomes))
}

// pairVerdict returns the winning run's arm, or "tie".
func pairVerdict(t task, first, second run) string {
	prompt := fmt.Sprintf("Two independent code changes respond to this request from the repository owner:\n\n<request>\n%s\n</request>\n\nConsider correctness, completeness against the request, and the repository fit described by these items:\n%s\nDo not reward length or explanation. Reply with JSON {\"better\": \"X\" or \"Y\" or \"tie\", \"why\": \"at most 40 words\"}.\n\n<change label=\"X\">\n%s\n</change>\n\n<change label=\"Y\">\n%s\n</change>\n", t.Prompt, rubricText(t), blindDiff(first.ID), blindDiff(second.ID))
	reply, err := gemini(prompt)
	if err != nil {
		fatal(err)
	}
	var parsed struct{ Better string }
	json.Unmarshal([]byte(reply), &parsed)
	switch strings.ToUpper(strings.TrimSpace(parsed.Better)) {
	case "X":
		return first.Arm
	case "Y":
		return second.Arm
	}
	return "tie"
}
