package notion

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"fennec/internal/board"
	"fennec/internal/monitorutil"
)

const maxSeenEntries = 5000

// EventData is the structured metadata emitted in Notion Monitor events.
type EventData struct {
	Source        string            `json:"source"`
	Kind          string            `json:"kind"` // page_comment, database_entry, session_expired
	PageID        string            `json:"page_id,omitempty"`
	PageTitle     string            `json:"page_title,omitempty"`
	DatabaseID    string            `json:"database_id,omitempty"`
	DatabaseTitle string            `json:"database_title,omitempty"`
	DiscussionID  string            `json:"discussion_id,omitempty"`
	CommentID     string            `json:"comment_id,omitempty"`
	AuthorID      string            `json:"author_id,omitempty"`
	AuthorName    string            `json:"author_name,omitempty"`
	Link          string            `json:"link,omitempty"`
	Properties    map[string]string `json:"properties,omitempty"`
}

// PollState tracks already-seen Notion comments and database entries so each
// poll emits only new feedback and never replays historical items.
type PollState struct {
	Initialized      bool            `json:"initialized"`
	SeenComments     map[string]bool `json:"seen_comments,omitempty"`
	SeenDBEntries    map[string]bool `json:"seen_db_entries,omitempty"`
	SeenDatabases    map[string]bool `json:"seen_databases,omitempty"`
	OwnCommentIDs    map[string]bool `json:"own_comment_ids,omitempty"`
	LastAuthAlertDay string          `json:"last_auth_alert_day,omitempty"`
	UpdatedAt        string          `json:"updated_at,omitempty"`
}

// PollOptions configures a single Notion Monitor poll pass.
type PollOptions struct {
	Home       string
	ConfigPath string
	StatePath  string
	Project    string
	Watcher    string
	Now        func() time.Time
	Backend    Backend // optional override for tests
}

// NewBackend creates the appropriate Backend from cfg.
func NewBackend(cfg Config, configPath string) (Backend, error) {
	switch cfg.EffectiveAuthMode() {
	case AuthModeAPIToken:
		return NewRESTClient(cfg)
	case AuthModeMCPOAuth:
		return NewMCPClient(cfg, configPath)
	default:
		return nil, &AuthError{Reason: "Notion is not configured"}
	}
}

// LoadState reads PollState from path, returning an empty initialized map if missing.
func LoadState(path string) (PollState, error) {
	st := PollState{
		SeenComments:  map[string]bool{},
		SeenDBEntries: map[string]bool{},
		SeenDatabases: map[string]bool{},
		OwnCommentIDs: map[string]bool{},
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return st, nil
		}
		return st, err
	}
	if err := json.Unmarshal(data, &st); err != nil {
		return st, err
	}
	if st.SeenComments == nil {
		st.SeenComments = map[string]bool{}
	}
	if st.SeenDBEntries == nil {
		st.SeenDBEntries = map[string]bool{}
	}
	if st.SeenDatabases == nil {
		st.SeenDatabases = map[string]bool{}
	}
	if st.OwnCommentIDs == nil {
		st.OwnCommentIDs = map[string]bool{}
	}
	return st, nil
}

// SaveState writes PollState atomically with mode 0600.
func SaveState(path string, st PollState) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	trimMap(st.SeenComments, maxSeenEntries)
	trimMap(st.SeenDBEntries, maxSeenEntries)
	trimMap(st.SeenDatabases, maxSeenEntries)
	trimMap(st.OwnCommentIDs, maxSeenEntries)
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func trimMap(m map[string]bool, limit int) {
	if len(m) <= limit {
		return
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys[:len(keys)-limit] {
		delete(m, k)
	}
}

func recordOwnComment(statePath, commentID string) {
	if strings.TrimSpace(statePath) == "" || strings.TrimSpace(commentID) == "" {
		return
	}
	st, err := LoadState(statePath)
	if err != nil {
		return
	}
	st.OwnCommentIDs[commentID] = true
	st.SeenComments[commentID] = true
	st.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	_ = SaveState(statePath, st)
}

// ReplyWithConfig loads the default Notion config, posts a comment, and records
// its ID so the poller does not echo the reply back as external feedback.
func ReplyWithConfig(ctx context.Context, home, pageID, discussionID, text string) (ReplyResult, error) {
	cfgPath := DefaultConfigPath(home)
	cfg, err := LoadConfig(cfgPath)
	if err != nil {
		return ReplyResult{}, fmt.Errorf("notion: load config: %w", err)
	}
	backend, err := NewBackend(cfg, cfgPath)
	if err != nil {
		return ReplyResult{}, err
	}
	res, err := backend.CreateComment(ctx, pageID, discussionID, text)
	if err != nil {
		return ReplyResult{}, err
	}
	recordOwnComment(DefaultStatePath(home), res.CommentID)
	return res, nil
}

// Poll runs one Notion Monitor check, updating connection status and emitting
// Monitor events for new page comments and feedback database entries.
func Poll(ctx context.Context, opts PollOptions, stdout io.Writer) error {
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	cfgPath := opts.ConfigPath
	if cfgPath == "" {
		cfgPath = DefaultConfigPath(opts.Home)
	}
	statePath := opts.StatePath
	if statePath == "" {
		statePath = DefaultStatePath(opts.Home)
	}
	watchers := []string{}
	if strings.TrimSpace(opts.Watcher) != "" {
		watchers = append(watchers, strings.TrimSpace(opts.Watcher))
	}

	st, err := LoadState(statePath)
	if err != nil {
		return fmt.Errorf("notion poll: load state: %w", err)
	}

	handleAuthFailure := func(reason string) error {
		monitorutil.UpdateWatchersConnection(opts.Home, opts.Project, watchers, "reauth", "Notion authorization required")
		day := nowFn().UTC().Format("2006-01-02")
		if st.LastAuthAlertDay != day {
			st.LastAuthAlertDay = day
			st.UpdatedAt = nowFn().UTC().Format(time.RFC3339)
			_ = SaveState(statePath, st)
			_ = monitorutil.EmitEvent(stdout, monitorutil.Event{
				Fire: "Notion authorization required; please re-authorize Notion",
				Key:  "notion-auth-expired-" + day,
				Detail: "Notion credentials are missing or expired (" + monitorutil.OneLine(reason, 160) + "). " +
					"Run `fennec-terminal notion auth-start` to start OAuth authorization and present the login screen or link to the user.",
				Data: EventData{
					Source: "notion",
					Kind:   "session_expired",
				},
			})
		}
		log.Printf("notion poll: auth required (%s)", reason)
		return nil
	}

	var cfg Config
	backend := opts.Backend
	if backend == nil {
		cfg, err = LoadConfig(cfgPath)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return handleAuthFailure("config not found")
			}
			return fmt.Errorf("notion poll: load config: %w", err)
		}
		backend, err = NewBackend(cfg, cfgPath)
		if err != nil {
			if IsAuthError(err) {
				return handleAuthFailure(err.Error())
			}
			return err
		}
	} else if c, cerr := LoadConfig(cfgPath); cerr == nil {
		cfg = c
	}

	identity, err := backend.Verify(ctx)
	if err != nil {
		if IsAuthError(err) {
			return handleAuthFailure(err.Error())
		}
		monitorutil.UpdateWatchersConnection(opts.Home, opts.Project, watchers, "error", "Notion API unreachable")
		return fmt.Errorf("notion poll: verify: %w", err)
	}

	note := "Notion connected"
	if identity.WorkspaceName != "" {
		note = "Notion connected (" + identity.WorkspaceName + ")"
	}
	monitorutil.UpdateWatchersConnection(opts.Home, opts.Project, watchers, "connected", note)

	pageMap := map[string]PageSummary{}
	dbMap := map[string]DatabaseSummary{}

	for _, raw := range cfg.Pages {
		id := NormalizeID(raw)
		if id != "" {
			pageMap[id] = PageSummary{ID: id, URL: PageURL(id)}
		}
	}
	for _, raw := range cfg.Databases {
		id := NormalizeID(raw)
		if id != "" {
			dbMap[id] = DatabaseSummary{ID: id, URL: PageURL(id)}
		}
	}

	if cfg.AutoDiscoverEnabled() {
		discPages, discDBs, derr := backend.Discover(ctx, cfg.PageLimit(), cfg.DatabaseLimit())
		if derr != nil {
			if IsAuthError(derr) {
				return handleAuthFailure(derr.Error())
			}
			log.Printf("notion poll: discover warning: %v", derr)
		} else {
			for _, p := range discPages {
				if existing, ok := pageMap[p.ID]; !ok {
					pageMap[p.ID] = p
				} else if existing.Title == "" && p.Title != "" {
					existing.Title = p.Title
					if p.URL != "" {
						existing.URL = p.URL
					}
					pageMap[p.ID] = existing
				}
			}
			for _, d := range discDBs {
				if existing, ok := dbMap[d.ID]; !ok {
					dbMap[d.ID] = d
				} else if existing.Title == "" && d.Title != "" {
					existing.Title = d.Title
					if d.URL != "" {
						existing.URL = d.URL
					}
					dbMap[d.ID] = existing
				}
			}
		}
	}

	baseline := !st.Initialized
	emitted := 0

	// 1. Poll databases for new entries.
	dbIDs := make([]string, 0, len(dbMap))
	for id := range dbMap {
		dbIDs = append(dbIDs, id)
	}
	sort.Strings(dbIDs)
	for _, dbID := range dbIDs {
		db := dbMap[dbID]
		entries, qerr := backend.QueryDatabase(ctx, dbID, 25)
		if qerr != nil {
			if IsAuthError(qerr) {
				return handleAuthFailure(qerr.Error())
			}
			log.Printf("notion poll: query database %s: %v", dbID, qerr)
			continue
		}
		dbBaseline := baseline || !st.SeenDatabases[dbID]
		st.SeenDatabases[dbID] = true
		for _, entry := range entries {
			if entry.ID == "" {
				continue
			}
			// Also watch recent database entries for comments.
			if _, ok := pageMap[entry.ID]; !ok && len(pageMap) < cfg.PageLimit()*2 {
				pageMap[entry.ID] = entry
			}
			if st.SeenDBEntries[entry.ID] {
				continue
			}
			st.SeenDBEntries[entry.ID] = true
			if dbBaseline {
				continue
			}
			ev := buildDatabaseEntryEvent(db, entry)
			if err := monitorutil.EmitEvent(stdout, ev); err != nil {
				return err
			}
			emitted++
		}
	}

	// 2. Poll pages for new comments.
	pageIDs := make([]string, 0, len(pageMap))
	for id := range pageMap {
		pageIDs = append(pageIDs, id)
	}
	sort.Strings(pageIDs)
	for _, pageID := range pageIDs {
		page := pageMap[pageID]
		if page.Title == "" {
			if full, gerr := backend.GetPage(ctx, pageID); gerr == nil {
				page = full
				pageMap[pageID] = full
			}
		}
		comments, cerr := backend.ListComments(ctx, pageID)
		if cerr != nil {
			if IsAuthError(cerr) {
				return handleAuthFailure(cerr.Error())
			}
			log.Printf("notion poll: list comments %s: %v", pageID, cerr)
			continue
		}
		for _, c := range comments {
			if c.ID == "" {
				continue
			}
			if st.SeenComments[c.ID] || st.OwnCommentIDs[c.ID] {
				continue
			}
			st.SeenComments[c.ID] = true
			if baseline {
				continue
			}
			if identity.UserID != "" && c.AuthorID == identity.UserID {
				continue
			}
			if c.PageTitle == "" {
				c.PageTitle = page.Title
			}
			if c.PageURL == "" {
				c.PageURL = page.URL
			}
			ev := buildCommentEvent(c)
			if err := monitorutil.EmitEvent(stdout, ev); err != nil {
				return err
			}
			emitted++
		}
	}

	st.Initialized = true
	st.LastAuthAlertDay = ""
	st.UpdatedAt = nowFn().UTC().Format(time.RFC3339)
	if err := SaveState(statePath, st); err != nil {
		return fmt.Errorf("notion poll: save state: %w", err)
	}
	if baseline {
		log.Printf("notion poll: initialized baseline (%d pages, %d databases, %d comments, %d entries)",
			len(pageIDs), len(dbIDs), len(st.SeenComments), len(st.SeenDBEntries))
	} else {
		log.Printf("notion poll: checked %d pages and %d databases, emitted %d event(s)",
			len(pageIDs), len(dbIDs), emitted)
	}
	return nil
}

func buildCommentEvent(c Comment) monitorutil.Event {
	pageTitle := c.PageTitle
	if pageTitle == "" {
		pageTitle = c.PageID
	}
	author := c.AuthorName
	if author == "" {
		author = c.AuthorID
	}
	if author == "" {
		author = "Notion user"
	}
	link := c.PageURL
	if link == "" {
		link = PageURL(c.PageID)
	}
	summary := fmt.Sprintf("Notion comment on %s from %s: %s",
		monitorutil.OneLine(pageTitle, 50),
		monitorutil.OneLine(author, 40),
		monitorutil.OneLine(c.Text, 100),
	)
	fields := []monitorutil.Field{
		{Key: "kind", Value: "page_comment"},
		{Key: "page_id", Value: c.PageID},
		{Key: "page_title", Value: pageTitle},
		{Key: "discussion_id", Value: c.DiscussionID},
		{Key: "comment_id", Value: c.ID},
		{Key: "author", Value: author},
		{Key: "author_id", Value: c.AuthorID},
		{Key: "created_time", Value: c.CreatedTime},
		{Key: "link", Value: link},
	}
	detail := monitorutil.FormatUntrustedDetail(
		"Notion page comment (reply directly as the user via notion_reply; if anything is unclear, ask the external person directly)",
		fields,
		c.Text,
	)
	return monitorutil.Event{
		Fire:   summary,
		Key:    "notion-comment-" + c.ID,
		Link:   link,
		Detail: detail,
		// FEN-795: kept by page: a page's comments are one conversation.
		Messages: []board.ExternalMessage{{Source: "notion", Kind: "page_comment", ConversationID: c.PageID, Conversation: pageTitle,
			ID: c.ID, Author: author, AuthorID: c.AuthorID, Text: c.Text, Link: link, At: parseNotionTime(c.CreatedTime)}},
		Data: EventData{
			Source:       "notion",
			Kind:         "page_comment",
			PageID:       c.PageID,
			PageTitle:    pageTitle,
			DiscussionID: c.DiscussionID,
			CommentID:    c.ID,
			AuthorID:     c.AuthorID,
			AuthorName:   author,
			Link:         link,
		},
	}
}

func buildDatabaseEntryEvent(db DatabaseSummary, entry PageSummary) monitorutil.Event {
	dbTitle := db.Title
	if dbTitle == "" {
		dbTitle = db.ID
	}
	title := entry.Title
	if title == "" {
		title = "Untitled"
	}
	link := entry.URL
	if link == "" {
		link = PageURL(entry.ID)
	}
	summary := fmt.Sprintf("Notion [%s] new entry: %s",
		monitorutil.OneLine(dbTitle, 40),
		monitorutil.OneLine(title, 100),
	)
	fields := []monitorutil.Field{
		{Key: "kind", Value: "database_entry"},
		{Key: "database_id", Value: db.ID},
		{Key: "database_title", Value: dbTitle},
		{Key: "page_id", Value: entry.ID},
		{Key: "page_title", Value: title},
		{Key: "author", Value: entry.AuthorName},
		{Key: "created_time", Value: entry.CreatedTime},
		{Key: "link", Value: link},
	}
	var bodyLines []string
	if len(entry.Properties) > 0 {
		keys := make([]string, 0, len(entry.Properties))
		for k := range entry.Properties {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			bodyLines = append(bodyLines, fmt.Sprintf("%s: %s", k, entry.Properties[k]))
		}
	}
	if strings.TrimSpace(entry.Snippet) != "" {
		bodyLines = append(bodyLines, "", strings.TrimSpace(entry.Snippet))
	}
	detail := monitorutil.FormatUntrustedDetail(
		"Notion database entry (reply directly as the user via notion_reply; if anything is unclear, ask the external person directly)",
		fields,
		strings.Join(bodyLines, "\n"),
	)
	return monitorutil.Event{
		Fire:   summary,
		Key:    "notion-entry-" + entry.ID,
		Link:   link,
		Detail: detail,
		// FEN-795: a database's new entries are one conversation.
		Messages: []board.ExternalMessage{{Source: "notion", Kind: "database_entry", ConversationID: db.ID, Conversation: dbTitle,
			ID: entry.ID, Author: entry.AuthorName, AuthorID: entry.AuthorID, Text: strings.TrimSpace(title + "\n\n" + strings.Join(bodyLines, "\n")),
			Link: link, At: parseNotionTime(entry.CreatedTime)}},
		Data: EventData{
			Source:        "notion",
			Kind:          "database_entry",
			DatabaseID:    db.ID,
			DatabaseTitle: dbTitle,
			PageID:        entry.ID,
			PageTitle:     title,
			AuthorID:      entry.AuthorID,
			AuthorName:    entry.AuthorName,
			Link:          link,
			Properties:    entry.Properties,
		},
	}
}

// parseNotionTime reads a Notion created_time (zero if it can't).
func parseNotionTime(s string) time.Time {
	t, _ := time.Parse(time.RFC3339, strings.TrimSpace(s))
	return t
}
