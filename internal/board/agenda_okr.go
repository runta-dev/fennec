package board

import (
	"math"
	"regexp"
	"strconv"
	"strings"
)

type AgendaObjective struct {
	ID      string            `json:"id"`
	Title   string            `json:"title"`
	Results []AgendaKeyResult `json:"results"`
}

type AgendaKeyResult struct {
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	Line     string   `json:"line"`
	Current  string   `json:"current,omitempty"`
	Target   string   `json:"target,omitempty"`
	Progress *float64 `json:"progress,omitempty"`
	Done     bool     `json:"done"`
}

var objectiveID = regexp.MustCompile(`^O([1-9][0-9]*)[\s:：.]+(.+)$`)
var keyResultID = regexp.MustCompile(`^KR([1-9][0-9]*)[\s:：.]+(.+)$`)
var keyResultRef = regexp.MustCompile(`\[?(O[1-9][0-9]*)[·.]?(KR[1-9][0-9]*)\]?`)
var krBaseline = regexp.MustCompile(`(?i)\s*\(baseline:\s*([^()]+)\)\s*$`)
var krReading = regexp.MustCompile(`^([+-]?[0-9]+(?:\.[0-9]+)?)\s*([^0-9]*)$`)
var krCurrent = regexp.MustCompile(`([+-]?[0-9]+(?:\.[0-9]+)?)\s*([^0-9:：]*)$`)

func AgendaKRRef(line string) string {
	match := keyResultRef.FindStringSubmatch(line)
	if match == nil {
		return ""
	}
	return match[1] + "·" + match[2]
}

func AgendaObjectives(body string) ([]AgendaObjective, string) {
	var objectives []AgendaObjective
	var remainder []string
	fence := ""
	for _, line := range strings.Split(body, "\n") {
		trimmed := strings.TrimSpace(line)
		if fence != "" {
			remainder = append(remainder, line)
			if strings.HasPrefix(trimmed, fence) {
				fence = ""
			}
			continue
		}
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			fence = trimmed[:3]
			remainder = append(remainder, line)
			continue
		}
		text, _, done, item := AgendaItem(line)
		if match := objectiveID.FindStringSubmatch(text); item && match != nil && line == strings.TrimLeft(line, " \t") {
			objectives = append(objectives, AgendaObjective{ID: "O" + match[1], Title: match[2], Results: []AgendaKeyResult{}})
			continue
		}
		if match := keyResultID.FindStringSubmatch(text); item && match != nil && len(objectives) > 0 {
			objective := &objectives[len(objectives)-1]
			result := AgendaKeyResult{ID: objective.ID + "·KR" + match[1], Title: match[2], Line: text, Done: done}
			result.measurement()
			objective.Results = append(objective.Results, result)
			continue
		}
		remainder = append(remainder, line)
	}
	return objectives, strings.TrimSpace(strings.Join(remainder, "\n"))
}

func (result *AgendaKeyResult) measurement() {
	text := result.Title
	baseline := krBaseline.FindStringSubmatch(text)
	if baseline != nil {
		text = strings.TrimSpace(krBaseline.ReplaceAllString(text, ""))
	}
	left, right, arrow := strings.Cut(text, "→")
	if arrow {
		result.Target = strings.TrimSpace(right)
		if reading := krCurrent.FindStringIndex(left); reading != nil {
			result.Current = strings.TrimSpace(left[reading[0]:])
			result.Title = strings.TrimRight(strings.TrimSpace(left[:reading[0]]), ":：")
		}
		if result.Current == "" {
			if index := strings.LastIndexAny(left, ":："); index >= 0 {
				result.Title = strings.TrimSpace(left[:index])
				result.Current = strings.TrimSpace(strings.TrimLeft(left[index:], ":："))
			} else {
				result.Target = ""
			}
		}
	}
	if result.Done {
		progress := 1.0
		result.Progress = &progress
		return
	}
	if baseline == nil || result.Current == "" {
		return
	}
	current, unit, currentOK := krNumber(result.Current)
	target, targetUnit, targetOK := krNumber(result.Target)
	start, startUnit, startOK := krNumber(baseline[1])
	if !currentOK || !targetOK || !startOK || unit != targetUnit || unit != startUnit || start == target {
		return
	}
	progress := math.Max(0, math.Min(1, (current-start)/(target-start)))
	result.Progress = &progress
}

func krNumber(text string) (float64, string, bool) {
	match := krReading.FindStringSubmatch(strings.TrimSpace(text))
	if match == nil {
		return 0, "", false
	}
	value, err := strconv.ParseFloat(match[1], 64)
	return value, strings.TrimSpace(match[2]), err == nil
}
