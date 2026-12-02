package board

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// FEN-555: Integrations list the external services connected to this account.
// The owner agent creates and maintains them (with agent-drawn monochrome line
// SVG icons using the same rules as Routines). Each integration links to the
// Routine(s) that monitor or keep it alive instead of running a separate
// listener service.

const (
	IntegrationConnected    = "connected"
	IntegrationReauth       = "reauth"
	IntegrationDisconnected = "disconnected"
	IntegrationError        = "error"
)

var integrationIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

// IntegrationRoutineRef identifies a Routine linked to an integration.
type IntegrationRoutineRef struct {
	Project string `json:"project"`
	Name    string `json:"name"`
}

// Integration is one external service connected to the account.
type Integration struct {
	ID          string                  `json:"id"`
	Title       string                  `json:"title"`
	Description string                  `json:"description,omitempty"`
	Icon        string                  `json:"icon,omitempty"`
	Status      string                  `json:"status"`
	StatusText  string                  `json:"status_text,omitempty"`
	Routines    []IntegrationRoutineRef `json:"routines,omitempty"`
	UpdatedAt   int64                   `json:"updated_at"`
}

// IntegrationsFile is stored at <board-root>/integrations.json.
type IntegrationsFile struct {
	Integrations []Integration `json:"integrations"`
}

// IntegrationRoutineView enriches a linked RoutineRef with live routine metadata.
type IntegrationRoutineView struct {
	Project string `json:"project"`
	Name    string `json:"name"`
	Title   string `json:"title,omitempty"`
	Summary string `json:"summary,omitempty"`
	Icon    string `json:"icon,omitempty"`
	State   string `json:"state,omitempty"`
	Health  string `json:"health,omitempty"`
}

// IntegrationView is the API representation returned to Desktop and iOS clients.
type IntegrationView struct {
	Integration
	RoutineViews []IntegrationRoutineView `json:"routine_views,omitempty"`
}

// IntegrationsResponse is the JSON payload for GET /v1/integrations.
type IntegrationsResponse struct {
	Integrations []IntegrationView `json:"integrations"`
}

func (s Store) integrationsPath() string {
	return filepath.Join(s.root(), "integrations.json")
}

// NormalizeIntegration validates and canonicalizes an integration before saving.
func NormalizeIntegration(item Integration) (Integration, error) {
	item.ID = strings.TrimSpace(strings.ToLower(item.ID))
	if !integrationIDPattern.MatchString(item.ID) {
		return Integration{}, fmt.Errorf("%w: integration id must be lowercase letters, digits, and dashes (max 64 chars)", ErrInvalid)
	}
	item.Title = strings.TrimSpace(item.Title)
	if item.Title == "" {
		return Integration{}, fmt.Errorf("%w: integration title is required", ErrInvalid)
	}
	if len([]rune(item.Title)) > 120 {
		return Integration{}, fmt.Errorf("%w: integration title must be at most 120 characters", ErrInvalid)
	}
	item.Description = strings.TrimSpace(item.Description)
	if len([]rune(item.Description)) > 300 {
		return Integration{}, fmt.Errorf("%w: integration description must be at most 300 characters", ErrInvalid)
	}
	item.Status = strings.TrimSpace(strings.ToLower(item.Status))
	if item.Status == "" {
		item.Status = IntegrationConnected
	}
	switch item.Status {
	case IntegrationConnected, IntegrationReauth, IntegrationDisconnected, IntegrationError:
	default:
		return Integration{}, fmt.Errorf("%w: unsupported integration status %q", ErrInvalid, item.Status)
	}
	item.StatusText = strings.TrimSpace(item.StatusText)
	if len([]rune(item.StatusText)) > 300 {
		return Integration{}, fmt.Errorf("%w: integration status_text must be at most 300 characters", ErrInvalid)
	}
	icon, err := SanitizeWatcherIcon(item.Icon)
	if err != nil {
		return Integration{}, fmt.Errorf("%w: %s", ErrInvalid, err.Error())
	}
	item.Icon = icon

	seen := map[string]bool{}
	var routines []IntegrationRoutineRef
	for _, ref := range item.Routines {
		project := strings.TrimSpace(ref.Project)
		name := strings.TrimSpace(strings.ToLower(ref.Name))
		if project == "" || name == "" {
			continue
		}
		key := project + "/" + name
		if seen[key] {
			continue
		}
		seen[key] = true
		routines = append(routines, IntegrationRoutineRef{Project: project, Name: name})
	}
	item.Routines = routines
	return item, nil
}

// Integrations reads the stored integrations file. Missing file returns empty.
func (s Store) Integrations() (IntegrationsFile, error) {
	var f IntegrationsFile
	if err := readJSON(s.integrationsPath(), &f); err != nil {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, ErrNotFound) {
			return IntegrationsFile{Integrations: []Integration{}}, nil
		}
		return IntegrationsFile{}, err
	}
	if f.Integrations == nil {
		f.Integrations = []Integration{}
	}
	return f, nil
}

// UpsertIntegration creates or updates an integration by id.
func (s Store) UpsertIntegration(item Integration) (Integration, error) {
	clean, err := NormalizeIntegration(item)
	if err != nil {
		return Integration{}, err
	}
	unlock, err := s.lock()
	if err != nil {
		return Integration{}, err
	}
	defer unlock()

	f, err := s.Integrations()
	if err != nil {
		return Integration{}, err
	}
	clean.UpdatedAt = time.Now().UnixMilli()
	idx := slices.IndexFunc(f.Integrations, func(x Integration) bool { return x.ID == clean.ID })
	if idx >= 0 {
		f.Integrations[idx] = clean
	} else {
		f.Integrations = append(f.Integrations, clean)
	}
	if err := writeJSON(s.integrationsPath(), f); err != nil {
		return Integration{}, err
	}
	return clean, nil
}

// RemoveIntegration deletes an integration by id.
func (s Store) RemoveIntegration(id string) error {
	id = strings.TrimSpace(strings.ToLower(id))
	if !integrationIDPattern.MatchString(id) {
		return fmt.Errorf("%w: invalid integration id", ErrInvalid)
	}
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()

	f, err := s.Integrations()
	if err != nil {
		return err
	}
	idx := slices.IndexFunc(f.Integrations, func(x Integration) bool { return x.ID == id })
	if idx < 0 {
		return fmt.Errorf("%w: integration %q", ErrNotFound, id)
	}
	f.Integrations = slices.Delete(f.Integrations, idx, idx+1)
	return writeJSON(s.integrationsPath(), f)
}

// IntegrationsView returns all integrations enriched with linked routine metadata.
func (s Store) IntegrationsView() (IntegrationsResponse, error) {
	f, err := s.Integrations()
	if err != nil {
		return IntegrationsResponse{}, err
	}
	out := make([]IntegrationView, 0, len(f.Integrations))
	watcherCache := map[string]WatcherFile{}
	ingestionCache := map[string]IngestionFeed{}
	for _, item := range f.Integrations {
		out = append(out, s.enrichIntegration(item, watcherCache, ingestionCache))
	}
	return IntegrationsResponse{Integrations: out}, nil
}

// IntegrationView returns one integration enriched with linked routine metadata.
func (s Store) IntegrationView(id string) (IntegrationView, error) {
	id = strings.TrimSpace(strings.ToLower(id))
	f, err := s.Integrations()
	if err != nil {
		return IntegrationView{}, err
	}
	for _, item := range f.Integrations {
		if item.ID == id {
			return s.enrichIntegration(item, map[string]WatcherFile{}, map[string]IngestionFeed{}), nil
		}
	}
	return IntegrationView{}, fmt.Errorf("%w: integration %q", ErrNotFound, id)
}

func (s Store) enrichIntegration(item Integration, watcherCache map[string]WatcherFile, ingestionCache map[string]IngestionFeed) IntegrationView {
	view := IntegrationView{Integration: item}
	for _, ref := range item.Routines {
		rv := IntegrationRoutineView{
			Project: ref.Project,
			Name:    ref.Name,
			Title:   ref.Name,
			State:   "missing",
		}
		wf, ok := watcherCache[ref.Project]
		if !ok {
			if loaded, err := s.Watchers(ref.Project); err == nil {
				wf = loaded
			}
			watcherCache[ref.Project] = wf
		}
		if w := wf.Find(ref.Name); w != nil {
			if w.Title != "" {
				rv.Title = w.Title
			}
			rv.Summary = w.What
			rv.Icon = w.Icon
			rv.State = w.State
		}
		feed, ok := ingestionCache[ref.Project]
		if !ok {
			if loaded, err := s.Ingestions(ref.Project); err == nil {
				feed = loaded
			}
			ingestionCache[ref.Project] = feed
		}
		for _, st := range feed.Ingestions {
			if st.Name != ref.Name {
				continue
			}
			if rv.Title == ref.Name && st.Title != "" {
				rv.Title = st.Title
			}
			if rv.Summary == "" && st.Reason != "" {
				rv.Summary = st.Reason
			}
			rv.Health = string(st.Health)
			if rv.State == "missing" {
				rv.State = WatcherActive
			}
			break
		}
		view.RoutineViews = append(view.RoutineViews, rv)
	}
	return view
}
