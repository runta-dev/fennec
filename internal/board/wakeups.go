package board

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

// Wake cause constants shared between the owner runtime, wake log and clients.
const (
	WakeCausePerson      = "person"
	WakeCauseThread      = "thread"
	WakeCauseMonitor     = "monitor"
	WakeCauseExternal    = "external"
	WakeCauseWorkSession = "work_session"
	WakeCauseScheduled   = "scheduled"
)

// Wake kind constants classifying timeline records without parsing English summaries (FEN-938).
const (
	WakeKindHighlight = "highlight"
	WakeKindDecision  = "decision"
	WakeKindFix       = "fix"
	WakeKindAnswered  = "answered"
	WakeKindAccepted  = "accepted"
	WakeKindFiled     = "filed"
	WakeKindUpdate    = "update"
)

// WakeThreadRef is a clickable thread reference associated with a wake.
type WakeThreadRef struct {
	Ref    string `json:"ref"`
	Number int    `json:"number"`
	Title  string `json:"title,omitempty"`
}

// WakeRecord is one persisted owner-agent wake in owner-wakes.jsonl (UTC),
// also used for Activity timeline items served to clients.
type WakeRecord struct {
	ID        string          `json:"id"`
	At        time.Time       `json:"at"`
	Finished  time.Time       `json:"finished,omitempty"`
	Causes    []string        `json:"causes,omitempty"`
	Summary   string          `json:"summary"`
	Detail    string          `json:"detail,omitempty"`
	Kind      string          `json:"kind,omitempty"`
	Highlight bool            `json:"highlight,omitempty"`
	Noop      bool            `json:"noop,omitempty"`
	Threads   []WakeThreadRef `json:"threads,omitempty"`
	Messages  []int           `json:"messages,omitempty"`
	Tokens    int             `json:"tokens,omitempty"`
	Outcome   string          `json:"outcome,omitempty"`
}

// WakeHeatmapHour is one 1-hour cell in the 7-day x 24-hour wake heatmap.
type WakeHeatmapHour struct {
	Count  int            `json:"count,omitempty"`
	Causes map[string]int `json:"causes,omitempty"`
}

// WakeHeatmapDay is one day row (24 hourly cells) in the client's local timezone.
type WakeHeatmapDay struct {
	Date  string            `json:"date"`
	Hours []WakeHeatmapHour `json:"hours"`
}

// WakeupsResponse is the compact payload returned by GET /v1/projects/{id}/wakeups.
type WakeupsResponse struct {
	Days       int              `json:"days"`
	Total      int              `json:"total"`
	Total24h   int              `json:"total_24h"`
	MaxHour    int              `json:"max_hour"`
	TZOffset   int              `json:"tz_offset"`
	Heatmap    []WakeHeatmapDay `json:"heatmap,omitempty"`
	Events     []WakeRecord     `json:"events"`
	NextBefore string           `json:"next_before,omitempty"`
	HasMore    bool             `json:"has_more"`
}

// WakeFile is the append-only per-project owner wake log.
func WakeFile(mainDir string) string {
	return filepath.Join(mainDir, "owner-wakes.jsonl")
}

// AppendWake appends one wake record (in UTC) to the project's wake log.
func AppendWake(mainDir string, rec WakeRecord) error {
	if mainDir == "" {
		return nil
	}
	if err := os.MkdirAll(mainDir, 0700); err != nil {
		return err
	}
	rec.At = rec.At.UTC()
	if !rec.Finished.IsZero() {
		rec.Finished = rec.Finished.UTC()
	}
	if rec.ID == "" {
		rec.ID = fmt.Sprintf("w-%d", rec.At.UnixNano())
	}
	data, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(WakeFile(mainDir), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(data, '\n'))
	return err
}

// WakeCauseForMessage classifies a triggering channel message into a canonical
// wake cause.
func WakeCauseForMessage(m MainMessage) string {
	if m.Wake != nil {
		ing := strings.ToLower(m.Wake.Ingestion)
		kind := strings.ToLower(m.Wake.Kind)
		switch {
		case kind == "form-response":
			return WakeCausePerson
		case ing == AgendaName || ing == DemandReviewName || kind == "agenda" || kind == "demand":
			return WakeCauseWorkSession
		case ing == "agenda-align" || kind == "align" || kind == "summary" || kind == "daily" || kind == "needs-you" || kind == "onboard":
			return WakeCauseScheduled
		case kind == "external" || isExternalIngestion(ing):
			return WakeCauseExternal
		default:
			return WakeCauseMonitor
		}
	}
	if m.Event != nil {
		return WakeCauseThread
	}
	if !m.Agent && !m.System {
		return WakeCausePerson
	}
	return WakeCauseScheduled
}

func isExternalIngestion(name string) bool {
	for _, token := range []string{"discord", "gmail", "email", "mail", "notion", "linear", "slack", "telegram", "github"} {
		if strings.Contains(name, token) {
			return true
		}
	}
	return false
}

// Wakeups reads the last 30 days of owner wake records for project, builds the
// 30x24 heatmap in the requested timezone offset (minutes east of UTC), and
// returns a lazy-loaded page of Activities timeline events.
func (s Store) Wakeups(project string, tzOffsetMinutes int, before time.Time, limit int, includeHeatmap bool) (WakeupsResponse, error) {
	const windowDays = 30
	if limit <= 0 {
		limit = 50
	}
	if limit > 150 {
		limit = 150
	}
	// Clamp timezone offset to valid IANA bounds (-12h .. +14h).
	if tzOffsetMinutes < -720 || tzOffsetMinutes > 840 {
		tzOffsetMinutes = 0
	}
	loc := time.FixedZone("", tzOffsetMinutes*60)
	nowLocal := time.Now().In(loc)
	startLocal := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, loc).AddDate(0, 0, -(windowDays - 1))
	startUTC := startLocal.UTC()

	mainDir := s.MainDir(project)
	records := readWakeLog(WakeFile(mainDir), startUTC)

	// Backfill any earlier wakes in the 30-day window from owner-usage.jsonl so
	// existing projects immediately show real history before owner-wakes.jsonl
	// has accumulated a full month.
	usagePath := filepath.Join(mainDir, "owner-usage.jsonl")
	if legacy := readLegacyUsageWakes(usagePath, startUTC, records, s, project); len(legacy) > 0 {
		records = append(records, legacy...)
	}

	// Sort newest first for timeline pagination.
	sort.Slice(records, func(i, j int) bool {
		if !records[i].At.Equal(records[j].At) {
			return records[i].At.After(records[j].At)
		}
		return records[i].ID > records[j].ID
	})

	resp := WakeupsResponse{
		Days:     windowDays,
		TZOffset: tzOffsetMinutes,
		Events:   []WakeRecord{},
	}

	cutoff24h := nowLocal.Add(-24 * time.Hour).UTC()
	for _, rec := range records {
		if !rec.At.Before(cutoff24h) {
			resp.Total24h++
		}
	}

	if includeHeatmap {
		heatmap := make([]WakeHeatmapDay, windowDays)
		for d := 0; d < windowDays; d++ {
			dayDate := startLocal.AddDate(0, 0, d)
			heatmap[d] = WakeHeatmapDay{
				Date:  dayDate.Format("2006-01-02"),
				Hours: make([]WakeHeatmapHour, 24),
			}
		}
		for _, rec := range records {
			localAt := rec.At.In(loc)
			dayIdx := int(localAt.Sub(startLocal) / (24 * time.Hour))
			if dayIdx < 0 || dayIdx >= windowDays {
				continue
			}
			hour := localAt.Hour()
			if hour < 0 || hour >= 24 {
				continue
			}
			cell := &heatmap[dayIdx].Hours[hour]
			cell.Count++
			resp.Total++
			if cell.Count > resp.MaxHour {
				resp.MaxHour = cell.Count
			}
			if cell.Causes == nil {
				cell.Causes = make(map[string]int)
			}
			causes := rec.Causes
			if len(causes) == 0 {
				causes = []string{WakeCauseScheduled}
			}
			for _, c := range causes {
				cell.Causes[c]++
			}
		}
		resp.Heatmap = heatmap
	} else {
		resp.Total = len(records)
	}

	// Timeline pagination: prefer owner-maintained Activity entries when present;
	// fall back to substantive (non-noop) auto-generated wakes until the owner
	// writes its first activity entry.
	timeline := ownerActivityRecords(mainDir, startUTC)
	if len(timeline) == 0 {
		for _, rec := range records {
			if rec.Noop {
				continue
			}
			timeline = append(timeline, rec)
		}
	}
	for _, rec := range timeline {
		if !before.IsZero() && !rec.At.Before(before) {
			continue
		}
		if len(resp.Events) < limit {
			resp.Events = append(resp.Events, rec)
		} else {
			resp.HasMore = true
			break
		}
	}
	if resp.HasMore && len(resp.Events) > 0 {
		resp.NextBefore = fmt.Sprintf("%d", resp.Events[len(resp.Events)-1].At.UTC().UnixNano())
	}
	return resp, nil
}

func ownerActivityRecords(mainDir string, since time.Time) []WakeRecord {
	entries := ReadActivities(mainDir, since)
	if len(entries) == 0 {
		return nil
	}
	out := make([]WakeRecord, 0, len(entries))
	for _, e := range entries {
		out = append(out, WakeRecord{
			ID:        e.ID,
			At:        e.At,
			Summary:   e.Summary,
			Detail:    e.Detail,
			Kind:      e.Kind,
			Highlight: e.Highlight,
			Threads:   e.Threads,
			Messages:  e.Messages,
			Outcome:   "ok",
		})
	}
	return out
}

func readWakeLog(path string, since time.Time) []WakeRecord {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []WakeRecord
	reader := bufio.NewReader(f)
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 {
			var rec WakeRecord
			if json.Unmarshal(line, &rec) == nil && !rec.At.IsZero() && !rec.At.Before(since) {
				rec.At = rec.At.UTC()
				out = append(out, rec)
			}
		}
		if err != nil {
			break
		}
	}
	return out
}

type legacyUsageLine struct {
	At          time.Time                  `json:"at"`
	Finished    time.Time                  `json:"finished"`
	WakeTypes   []string                   `json:"wake_types"`
	MessageIDs  []int                      `json:"message_ids"`
	ToolResults map[string]json.RawMessage `json:"tool_results"`
	Usage       struct {
		Input      int `json:"input"`
		CacheRead  int `json:"cache_read"`
		CacheWrite int `json:"cache_write"`
		Output     int `json:"output"`
	} `json:"usage"`
	Messages int `json:"messages"`
}

func readLegacyUsageWakes(path string, since time.Time, existing []WakeRecord, s Store, project string) []WakeRecord {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	// Build fast lookup for deduplicating against existing owner-wakes.jsonl.
	existingTimes := make([]int64, len(existing))
	for i, r := range existing {
		existingTimes[i] = r.At.Unix()
	}
	sort.Slice(existingTimes, func(i, j int) bool { return existingTimes[i] < existingTimes[j] })
	hasNear := func(at time.Time) bool {
		sec := at.Unix()
		idx := sort.Search(len(existingTimes), func(i int) bool { return existingTimes[i] >= sec-2 })
		return idx < len(existingTimes) && existingTimes[idx] <= sec+2
	}

	// Load recent channel messages once so we can resolve thread refs and message details.
	msgByID := map[int]MainMessage{}
	if ch, err := s.Main(project); err == nil {
		for _, m := range ch.Messages {
			msgByID[m.ID] = m
		}
	}

	var out []WakeRecord
	reader := bufio.NewReader(f)
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 {
			var u legacyUsageLine
			if json.Unmarshal(line, &u) == nil && !u.At.IsZero() && !u.At.Before(since) && !hasNear(u.At) {
				out = append(out, legacyToWakeRecord(u, msgByID))
			}
		}
		if err != nil {
			if err != io.EOF {
				break
			}
			break
		}
	}
	return out
}

func legacyToWakeRecord(u legacyUsageLine, msgByID map[int]MainMessage) WakeRecord {
	causes := normalizeLegacyCauses(u.WakeTypes, u.MessageIDs, msgByID)
	var threads []WakeThreadRef
	seenRef := map[string]bool{}
	var personMsgIDs []int
	for _, id := range u.MessageIDs {
		if m, ok := msgByID[id]; ok {
			if m.Event != nil && m.Event.Ref != "" && !seenRef[m.Event.Ref] {
				seenRef[m.Event.Ref] = true
				threads = append(threads, WakeThreadRef{Ref: m.Event.Ref, Number: m.Event.Number, Title: m.Event.Title})
			}
			if !m.Agent && !m.System && m.Event == nil && m.Wake == nil {
				personMsgIDs = append(personMsgIDs, m.ID)
			}
		}
	}
	summary, kind, noop := summarizeLegacyWake(causes, personMsgIDs, threads, u.ToolResults)
	tokens := u.Usage.Input + u.Usage.CacheRead + u.Usage.CacheWrite + u.Usage.Output
	return WakeRecord{
		ID:       fmt.Sprintf("u-%d", u.At.UTC().UnixNano()),
		At:       u.At.UTC(),
		Finished: u.Finished.UTC(),
		Causes:   causes,
		Summary:  summary,
		Kind:     kind,
		Noop:     noop,
		Threads:  threads,
		Messages: u.MessageIDs,
		Tokens:   tokens,
		Outcome:  "ok",
	}
}

func normalizeLegacyCauses(raw []string, msgIDs []int, msgByID map[int]MainMessage) []string {
	var causes []string
	add := func(c string) {
		if c != "" && !slices.Contains(causes, c) {
			causes = append(causes, c)
		}
	}
	for _, id := range msgIDs {
		if m, ok := msgByID[id]; ok {
			add(WakeCauseForMessage(m))
		}
	}
	if len(causes) == 0 {
		for _, r := range raw {
			switch r {
			case "human":
				add(WakeCausePerson)
			case "thread_event":
				add(WakeCauseThread)
			case "work_session", "demand_review":
				add(WakeCauseWorkSession)
			case "agenda_alignment":
				add(WakeCauseScheduled)
			case "routine", "routine_review":
				add(WakeCauseMonitor)
			default:
				add(WakeCauseScheduled)
			}
		}
	}
	if len(causes) == 0 {
		add(WakeCauseScheduled)
	}
	sort.Strings(causes)
	return causes
}

func summarizeLegacyWake(causes []string, personMsgIDs []int, threads []WakeThreadRef, tools map[string]json.RawMessage) (summary, kind string, noop bool) {
	var parts []string
	_, hasPost := tools["post"]
	_, hasThread := tools["thread"]
	_, hasKnowledge := tools["knowledge"]
	_, hasForm := tools["form"]
	_, hasDiscord := tools["discord_reply"]
	_, hasNotion := tools["notion_reply"]

	if len(personMsgIDs) > 0 {
		if hasPost {
			parts = append(parts, fmt.Sprintf("Answered your message #%d", personMsgIDs[0]))
			kind = WakeKindAnswered
		} else {
			parts = append(parts, fmt.Sprintf("Handled your message #%d", personMsgIDs[0]))
		}
	} else if slices.Contains(causes, WakeCausePerson) && hasPost {
		parts = append(parts, "Answered your message")
		kind = WakeKindAnswered
	}
	if hasForm {
		parts = append(parts, "Asked a question")
		if kind == "" {
			kind = WakeKindDecision
		}
	}
	if len(threads) > 0 {
		if hasThread {
			parts = append(parts, fmt.Sprintf("Acted on %s", threads[0].Ref))
		} else {
			parts = append(parts, fmt.Sprintf("Reviewed %s", threads[0].Ref))
		}
		if kind == "" {
			kind = WakeKindUpdate
		}
	} else if hasThread {
		parts = append(parts, "Updated threads")
		if kind == "" {
			kind = WakeKindUpdate
		}
	}
	if hasDiscord {
		parts = append(parts, "Replied on Discord")
	}
	if hasNotion {
		parts = append(parts, "Replied on Notion")
	}
	if hasKnowledge && len(parts) < 2 {
		parts = append(parts, "Updated project notes")
		if kind == "" {
			kind = WakeKindUpdate
		}
	}
	if len(parts) == 0 {
		switch {
		case slices.Contains(causes, WakeCauseExternal):
			return "Checked external messages", "", true
		case slices.Contains(causes, WakeCauseMonitor):
			return "Checked monitor event", "", true
		case slices.Contains(causes, WakeCauseWorkSession):
			return "Reviewed Roadmap", "", true
		case slices.Contains(causes, WakeCauseThread):
			return "Checked thread event", "", true
		case hasPost:
			return "Posted in channel", "", false
		default:
			return "Checked project", "", true
		}
	}
	return strings.Join(parts, " · "), kind, false
}
