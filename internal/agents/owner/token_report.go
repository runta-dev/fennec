package owner

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"fennec/internal/board"
)

type TokenStatistic struct {
	Mean   float64 `json:"mean"`
	Median float64 `json:"median"`
	Sum    float64 `json:"sum"`
}

type TokenGroup struct {
	ToolResultRuns int                            `json:"tool_result_runs"`
	ToolResults    map[string]ToolResultStatistic `json:"tool_results,omitempty"`
	Runs           int                            `json:"runs"`
	Reused         int                            `json:"reused"`
	Inferred       int                            `json:"inferred_wake_types"`
	MissingUsage   int                            `json:"missing_usage_calls"`
	Metrics        map[string]TokenStatistic      `json:"metrics"`
	ComponentRuns  int                            `json:"component_runs"`
	Components     map[string]TokenStatistic      `json:"component_estimates"`
}

type TokenReport struct {
	From           time.Time             `json:"from"`
	Until          time.Time             `json:"until"`
	First          time.Time             `json:"first_run"`
	Last           time.Time             `json:"last_run"`
	Groups         map[string]TokenGroup `json:"groups"`
	IncompleteTail bool                  `json:"incomplete_tail"`
	Notes          []string              `json:"notes"`
}

func tokenStatistic(values []float64) TokenStatistic {
	if len(values) == 0 {
		return TokenStatistic{}
	}
	slices.Sort(values)
	var sum float64
	for _, value := range values {
		sum += value
	}
	middle := len(values) / 2
	median := values[middle]
	if len(values)%2 == 0 {
		median = (values[middle-1] + median) / 2
	}
	return TokenStatistic{Mean: sum / float64(len(values)), Median: median, Sum: sum}
}

func ReadTokenReport(reader io.Reader, from, until time.Time, history []board.MainMessage) (TokenReport, error) {
	report := TokenReport{From: from, Until: until, Groups: make(map[string]TokenGroup), Notes: []string{
		"One sample is a recorded Go owner run, including all successful model calls and any follow-up turns; not one API call or one reused conversation. Failed requests without returned usage are not measured.",
		"Input is uncached input; prompt = input + cache_read + cache_write. Provider usage is authoritative, but historical missing usage cannot be recovered from these rows.",
		"Legacy wake labels are inferred only for single-turn runs with the recorded number of messages within 5 seconds before the start; all other legacy rows remain unknown. Mixed runs form one group and are not counted twice.",
		"Component estimates sum transmitted text on each successful call (ASCII/3.7 + non-ASCII characters); exclude images, protocol framing and hidden provider instructions. They are not billed tokens or cache attribution. Legacy rows have no component measurements.",
		"Equivalent input tokens use the model/TTL prices recorded by the runtime; not subscription quota or a monetary charge. Compare like models and wake types.",
		"Tool result statistics count newly returned outputs once, including errors, by tool name: calls, bytes, estimated tokens and largest result. They do not multiply outputs replayed in later prompts. tool_result_runs counts instrumented runs; legacy missing results cannot be reconstructed.",
	}}
	groups := make(map[string][]usageRecord)
	buffer := bufio.NewReader(reader)
	for lineNumber := 1; ; lineNumber++ {
		line, err := buffer.ReadBytes('\n')
		if err != nil && err != io.EOF {
			return report, err
		}
		if len(line) == 0 {
			break
		}
		var record usageRecord
		if parseErr := json.Unmarshal(line, &record); parseErr != nil {
			if err == io.EOF {
				report.IncompleteTail = true
				break
			}
			return report, fmt.Errorf("usage line %d: %w", lineNumber, parseErr)
		}
		if record.At.Before(from) || !record.At.Before(until) {
			continue
		}
		if report.First.IsZero() || record.At.Before(report.First) {
			report.First = record.At
		}
		if record.At.After(report.Last) {
			report.Last = record.At
		}
		inferred := false
		if len(record.WakeTypes) == 0 && record.Turns == 1 && record.Messages > 0 {
			var candidates []board.MainMessage
			for _, message := range history {
				age := record.At.Sub(message.At)
				if !message.Agent && message.Notice == "" && age >= 0 && age <= 5*time.Second {
					candidates = append(candidates, message)
				}
			}
			if len(candidates) == record.Messages {
				record.addWakes(candidates)
				inferred = true
			}
		}
		kind := strings.Join(record.WakeTypes, "+")
		if kind == "" {
			kind = "unknown"
		}
		model := record.Model
		if model == "" {
			model = "unrecorded"
		}
		for _, key := range []string{"all", "wake/" + kind, "model/" + model, "model_wake/" + model + "/" + kind} {
			groups[key] = append(groups[key], record)
			group := report.Groups[key]
			if inferred {
				group.Inferred++
			}
			report.Groups[key] = group
		}
		if err == io.EOF {
			break
		}
	}
	for key, records := range groups {
		group := report.Groups[key]
		group.Runs = len(records)
		group.Metrics, group.Components = make(map[string]TokenStatistic), make(map[string]TokenStatistic)
		metrics, components := make(map[string][]float64), make(map[string][]float64)
		for _, record := range records {
			if record.ToolResults != nil {
				group.ToolResultRuns++
			}
			for name, result := range record.ToolResults {
				if group.ToolResults == nil {
					group.ToolResults = make(map[string]ToolResultStatistic)
				}
				total := group.ToolResults[name]
				total.Calls += result.Calls
				total.Bytes += result.Bytes
				total.Tokens += result.Tokens
				total.MaxTokens = max(total.MaxTokens, result.MaxTokens)
				group.ToolResults[name] = total
			}
			if record.Reused {
				group.Reused++
			}
			group.MissingUsage += record.MissingUsage
			for name, value := range map[string]float64{"input": float64(record.Calls.Input), "output": float64(record.Calls.Output), "cache_read": float64(record.Calls.CacheRead), "cache_write": float64(record.Calls.CacheWrite), "prompt": float64(record.Calls.Prompt()), "calls": float64(record.Calls.Calls), "turns": float64(record.Turns), "equivalent_input": record.Cost} {
				metrics[name] = append(metrics[name], value)
			}
			if record.Components != nil {
				group.ComponentRuns++
				for name := range record.Components {
					if _, ok := components[name]; !ok {
						components[name] = nil
					}
				}
			}
		}
		for name, values := range metrics {
			group.Metrics[name] = tokenStatistic(values)
		}
		for name := range components {
			var values []float64
			for _, record := range records {
				if record.Components != nil {
					values = append(values, record.Components[name])
				}
			}
			group.Components[name] = tokenStatistic(values)
		}
		report.Groups[key] = group
	}
	return report, nil
}

func TokenHistory(mainDir string) ([]board.MainMessage, error) {
	paths, err := filepath.Glob(filepath.Join(mainDir, "messages", "*.json"))
	if err != nil {
		return nil, err
	}
	paths = append(paths, filepath.Join(mainDir, "channel.json"))
	byID := make(map[int]board.MainMessage)
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		var channel board.MainChannel
		if err := json.Unmarshal(data, &channel); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		for _, message := range channel.Messages {
			byID[message.ID] = message
		}
	}
	var messages []board.MainMessage
	for _, message := range byID {
		messages = append(messages, message)
	}
	slices.SortFunc(messages, func(left, right board.MainMessage) int { return left.ID - right.ID })
	return messages, nil
}

func CurrentTokenSnapshot(home, project string) (map[string]float64, error) {
	store := board.Store{Home: home}
	channel, err := store.Main(project)
	if err != nil {
		return nil, err
	}
	if _, err := store.Project(project); err != nil {
		return nil, err
	}
	runner := Runner{Store: store}
	nextID := 1
	for _, message := range channel.Messages {
		nextID = max(nextID, message.ID+1)
	}
	prompt := runner.firstPromptIn(project, channel, []board.MainMessage{{ID: nextID, Body: "Token baseline snapshot", At: time.Now()}})
	return promptComponents([]chatMessage{{Role: "system", Content: runner.systemPrompt(project)}, {Role: "user", Content: prompt}}), nil
}
