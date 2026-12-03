package linear

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"

	"fennec/internal/board"
	"fennec/internal/monitorutil"
)

type PollOptions struct{ Home, Project, Monitor, Team, Label, LinearProject, TitleContains, State string }

type pollState struct {
	Scope    string               `json:"scope"`
	Since    time.Time            `json:"since"`
	Baseline time.Time            `json:"baseline"`
	Seen     map[string]time.Time `json:"seen"`
}

type person struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type issue struct {
	ID          string    `json:"id"`
	Identifier  string    `json:"identifier"`
	Title       string    `json:"title"`
	Description string    `json:"description"`
	URL         string    `json:"url"`
	CreatedAt   time.Time `json:"createdAt"`
	Creator     person    `json:"creator"`
}
type comment struct {
	ID        string    `json:"id"`
	Body      string    `json:"body"`
	URL       string    `json:"url"`
	CreatedAt time.Time `json:"createdAt"`
	User      person    `json:"user"`
	Issue     issue     `json:"issue"`
}
type pageInfo struct {
	HasNextPage bool   `json:"hasNextPage"`
	EndCursor   string `json:"endCursor"`
}
type connection[T any] struct {
	Nodes    []T      `json:"nodes"`
	PageInfo pageInfo `json:"pageInfo"`
}
type incoming struct {
	Event Event
	At    time.Time
}

func privateJSON(path string, value any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".linear-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err = file.Write(data); err != nil {
		file.Close()
		return err
	}
	if err = file.Sync(); err != nil {
		file.Close()
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func lock(path string) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		file.Close()
		return nil, errors.New("linear: another operation is running")
	}
	return func() { _ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN); _ = file.Close() }, nil
}

func (options PollOptions) filter() map[string]any {
	filter := map[string]any{"team": map[string]any{"id": map[string]string{"eq": options.Team}}}
	if options.Label != "" {
		filter["labels"] = map[string]any{"name": map[string]string{"eqIgnoreCase": options.Label}}
	}
	if options.LinearProject != "" {
		filter["project"] = map[string]any{"id": map[string]string{"eq": options.LinearProject}}
	}
	if options.TitleContains != "" {
		filter["title"] = map[string]string{"containsIgnoreCase": options.TitleContains}
	}
	return filter
}

func (client *Client) Poll(ctx context.Context, options PollOptions, output io.Writer) error {
	if options.Team == "" || options.Project == "" || options.Monitor == "" {
		return errors.New("linear poll: project, monitor and team are required")
	}
	if options.State == "" {
		directory := os.Getenv("FENNEC_TRIGGER_STATE")
		if directory == "" {
			directory = filepath.Join(options.Home, ".fen", "linear", "monitors", options.Project, options.Monitor)
		}
		options.State = filepath.Join(directory, "state.json")
	}
	unlock, err := lock(options.State + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	started := time.Now().UTC()
	identity, err := client.Viewer(ctx)
	if err != nil {
		return err
	}
	scopeJSON, _ := json.Marshal([]any{identity.Organization.ID, options.Project, options.Monitor, options.filter()})
	scopeHash := sha256.Sum256(scopeJSON)
	scope := hex.EncodeToString(scopeHash[:])
	var state pollState
	data, err := os.ReadFile(options.State)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if err == nil && json.Unmarshal(data, &state) != nil {
		return errors.New("linear: corrupt monitor checkpoint; refusing to replay history")
	}
	if state.Scope == "" || state.Scope != scope {
		if err := client.validateScope(ctx, options.Team, options.LinearProject); err != nil {
			return err
		}
		return privateJSON(options.State, pollState{Scope: scope, Since: started, Baseline: started, Seen: map[string]time.Time{}})
	}
	if state.Since.IsZero() || state.Baseline.IsZero() || state.Seen == nil {
		return errors.New("linear: incomplete monitor checkpoint")
	}
	window := state.Since.Add(-2 * time.Minute)
	dateFilter := map[string]string{"gte": window.Format(time.RFC3339Nano), "lte": started.Format(time.RFC3339Nano)}
	issueFilter := options.filter()
	issueFilter["createdAt"] = dateFilter
	issues, err := pages[issue](ctx, client, `query($filter: IssueFilter!, $after: String) { issues(first: 50, after: $after, filter: $filter, orderBy: createdAt) { nodes { id identifier title description url createdAt creator { id name } } pageInfo { hasNextPage endCursor } } }`, "issues", issueFilter)
	if err != nil {
		return err
	}
	comments, err := pages[comment](ctx, client, `query($filter: CommentFilter!, $after: String) { comments(first: 50, after: $after, filter: $filter, orderBy: createdAt) { nodes { id body url createdAt user { id name } issue { id identifier title url } } pageInfo { hasNextPage endCursor } } }`, "comments", map[string]any{"issue": options.filter(), "createdAt": dateFilter})
	if err != nil {
		return err
	}
	var events []incoming
	for _, item := range issues {
		events = append(events, incoming{At: item.CreatedAt, Event: buildEventAt(MessageData{Source: "linear", Kind: "issue", MessageID: item.ID, ChannelID: options.Team, AuthorID: item.Creator.ID, AuthorName: item.Creator.Name, Link: item.URL, ReplyTo: item.ID}, item.Identifier+" · "+item.Title, item.Description, item.CreatedAt)})
	}
	for _, item := range comments {
		if identity.ID != "" && item.User.ID == identity.ID {
			continue
		}
		events = append(events, incoming{At: item.CreatedAt, Event: buildEventAt(MessageData{Source: "linear", Kind: "comment", MessageID: item.ID, ChannelID: options.Team, AuthorID: item.User.ID, AuthorName: item.User.Name, Link: item.URL, ReplyTo: item.Issue.ID}, item.Issue.Identifier+" · "+item.Issue.Title, item.Body, item.CreatedAt)})
	}
	sort.SliceStable(events, func(left, right int) bool { return events[left].At.Before(events[right].At) })
	for index := range events {
		item := &events[index]
		if _, ok := state.Seen[item.Event.Key]; ok {
			continue
		}
		if item.At.Before(state.Baseline) {
			continue
		}
		if err := client.attach(ctx, filepath.Dir(options.State), &item.Event); err != nil {
			return err
		}
	}
	for _, item := range events {
		if _, ok := state.Seen[item.Event.Key]; ok {
			continue
		}
		if item.At.Before(state.Baseline) {
			continue
		}
		if err := json.NewEncoder(output).Encode(item.Event); err != nil {
			return err
		}
		state.Seen[item.Event.Key] = item.At
	}
	state.Since = started
	for key, created := range state.Seen {
		if created.Before(started.Add(-10 * time.Minute)) {
			delete(state.Seen, key)
		}
	}
	return privateJSON(options.State, state)
}

func pages[T any](ctx context.Context, client *Client, query, field string, filter any) ([]T, error) {
	var result []T
	after := ""
	visited := map[string]bool{}
	for {
		var response map[string]connection[T]
		if err := client.call(ctx, query, map[string]any{"filter": filter, "after": nilIfEmpty(after)}, &response); err != nil {
			return nil, err
		}
		page, ok := response[field]
		if !ok {
			return nil, errors.New("linear: missing page")
		}
		result = append(result, page.Nodes...)
		if !page.PageInfo.HasNextPage {
			return result, nil
		}
		after = page.PageInfo.EndCursor
		if after == "" || visited[after] {
			return nil, errors.New("linear: invalid pagination cursor")
		}
		visited[after] = true
	}
}

func nilIfEmpty(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func (client *Client) validateScope(ctx context.Context, team, project string) error {
	var result struct {
		Team *struct {
			ID string `json:"id"`
		} `json:"team"`
	}
	if err := client.call(ctx, `query($id:String!){ team(id:$id){id} }`, map[string]string{"id": team}, &result); err != nil {
		return err
	}
	if result.Team == nil || result.Team.ID != team {
		return errors.New("linear: team is not accessible")
	}
	if project != "" {
		var result struct {
			Project *struct {
				ID string `json:"id"`
			} `json:"project"`
		}
		if err := client.call(ctx, `query($id:String!){project(id:$id){id}}`, map[string]string{"id": project}, &result); err != nil {
			return err
		}
		if result.Project == nil || result.Project.ID != project {
			return errors.New("linear: project is not accessible")
		}
	}
	return nil
}

var markdownURL = regexp.MustCompile(`https://[^\s<>"\x60)]+`)

func (client *Client) attach(ctx context.Context, directory string, event *Event) error {
	links := map[string]bool{}
	candidates := markdownURL.FindAllString(event.Detail, -1)
	if event.Data.Kind == "issue" {
		after := ""
		visited := map[string]bool{}
		for {
			var result struct {
				Issue *struct {
					Attachments connection[struct {
						URL string `json:"url"`
					}] `json:"attachments"`
				} `json:"issue"`
			}
			if err := client.call(ctx, `query($id:String!,$after:String){issue(id:$id){attachments(first:50,after:$after){nodes{url} pageInfo{hasNextPage endCursor}}}}`, map[string]any{"id": event.Data.MessageID, "after": nilIfEmpty(after)}, &result); err != nil {
				return err
			}
			if result.Issue == nil {
				return errors.New("linear: issue disappeared before attachments were read")
			}
			for _, attachment := range result.Issue.Attachments.Nodes {
				candidates = append(candidates, attachment.URL)
			}
			if !result.Issue.Attachments.PageInfo.HasNextPage {
				break
			}
			after = result.Issue.Attachments.PageInfo.EndCursor
			if after == "" || visited[after] {
				return errors.New("linear: invalid attachment cursor")
			}
			visited[after] = true
		}
	}
	for _, raw := range candidates {
		parsed, err := url.Parse(raw)
		if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" || parsed.User != nil {
			continue
		}
		if links[raw] {
			continue
		}
		links[raw] = true
		if raw == event.Link || strings.HasPrefix(raw, "https://linear.app/") {
			continue
		}
		event.Data.Attachments = append(event.Data.Attachments, raw)
		file := monitorutil.Attachment{Name: filepath.Base(parsed.Path)}
		if len(event.Attachments) >= board.MaxAttachments {
			file.Skipped = "More files than can be attached to one channel message"
			event.Attachments = append(event.Attachments, file)
			continue
		}
		if parsed.Hostname() != "uploads.linear.app" || parsed.Port() != "" {
			file.Skipped = "External attachment link; open the source to view"
			event.Attachments = append(event.Attachments, file)
			continue
		}
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
		if err != nil {
			return err
		}
		request.Header.Set("Authorization", client.key)
		response, err := client.http.Do(request)
		if err != nil {
			return errors.New("linear: attachment download failed")
		}
		data, readErr := io.ReadAll(io.LimitReader(response.Body, board.MaxFileBytes+1))
		response.Body.Close()
		if readErr != nil {
			return errors.New("linear: attachment read failed")
		}
		if response.StatusCode != http.StatusOK || len(data) > board.MaxFileBytes {
			file.Skipped = "Attachment unavailable or exceeds the channel file limit; open the original link"
			event.Attachments = append(event.Attachments, file)
			continue
		}
		digest := sha256.Sum256(data)
		path := filepath.Join(directory, "attachments", hex.EncodeToString(digest[:]))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return err
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			return fmt.Errorf("linear: save attachment: %w", err)
		}
		event.Attachments = append(event.Attachments, monitorutil.Attachment{Name: filepath.Base(parsed.Path), Path: path, MediaType: response.Header.Get("Content-Type"), Size: int64(len(data))})
	}
	if len(event.Data.Attachments) > 0 {
		event.Detail += "\n\nAttachment source links (external data):\n" + strings.Join(event.Data.Attachments, "\n")
	}
	return nil
}

func shellQuote(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'" }

func (client *Client) Setup(ctx context.Context, home, project, monitor, config, team, label, linearProject, titleContains string, output io.Writer) error {
	if project == "" || monitor == "" || team == "" {
		return errors.New("linear setup: project, monitor and team are required")
	}
	identity, err := client.Viewer(ctx)
	if err != nil {
		return err
	}
	if err := client.validateScope(ctx, team, linearProject); err != nil {
		return err
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	executable, err = pinExecutable(home, executable)
	if err != nil {
		return err
	}
	command := shellQuote(executable) + " linear poll --project " + shellQuote(project) + " --monitor " + shellQuote(monitor) + " --config " + shellQuote(config) + " --team " + shellQuote(team)
	if label != "" {
		command += " --label " + shellQuote(label)
	}
	if linearProject != "" {
		command += " --linear-project " + shellQuote(linearProject)
	}
	if titleContains != "" {
		command += " --title-contains " + shellQuote(titleContains)
	}
	watcher := board.Watcher{Name: monitor, Title: "Linear", Service: "linear", ServiceTitle: "Linear", What: "New issues and comments in " + identity.Organization.Name, Connection: "connected", Watch: board.WatchSource{Kind: board.WatchScript, Run: command}, Every: board.Span(time.Minute), First: board.Span(time.Second), Wake: board.WakeRule{On: board.WakeFire}, Why: "Forward new Linear feedback, attachments and source links to this project. Ask before sending replies or creating issues."}
	store := board.Store{Home: home, Role: "cloud"}
	file, err := store.Watchers(project)
	if err != nil {
		return err
	}
	if file.Find(monitor) != nil {
		return errors.New("linear: monitor already exists; use the existing Monitor update flow")
	}
	message, err := store.ProposeWatcher(project, board.ProposeCreate, watcher, watcher.Why, 0)
	if err != nil {
		return err
	}
	return json.NewEncoder(output).Encode(map[string]any{"monitor": monitor, "message": message.ID, "connection": "connected"})
}

func pinExecutable(home, source string) (string, error) {
	path := filepath.Join(home, ".fen", "linear", "bin", "fennec-terminal")
	input, err := os.Open(source)
	if err != nil {
		return "", err
	}
	defer input.Close()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return "", err
	}
	output, err := os.CreateTemp(filepath.Dir(path), ".terminal-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(output.Name())
	if _, err := io.Copy(output, input); err != nil {
		output.Close()
		return "", err
	}
	if err := output.Chmod(0700); err != nil {
		output.Close()
		return "", err
	}
	if err := output.Close(); err != nil {
		return "", err
	}
	return path, os.Rename(output.Name(), path)
}
