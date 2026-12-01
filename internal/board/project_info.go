package board

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// Agents keep their project's description and icon (FEN-267): the run working
// on a request fills them in when they are missing and updates them when the
// person asks. The icon is an SVG the agent draws; RenderIcon turns it into
// the PNG data URL every client shows.

// RenderIcon renders an SVG file to a project icon data URL. fen and
// fennec-terminal set it (internal/projecticon); it is nil in the iPhone
// framework, which never runs agent commands.
var RenderIcon func(path string) (string, error)

// maxDescription is the longest project description, in characters.
const maxDescription = 300

// IconStyle describes how a project icon should look (FEN-380): flat, one
// solid colour behind one simple white mark. Every app draws project icons
// as circles, like Grok Bot's avatars, so the mark stays inside the centre.
const IconStyle = `Icon style (flat, like Fennec's other project icons): a square SVG with viewBox="0 0 256 256". Fill the whole square with one solid background colour, a <rect width="256" height="256"> with no rounded corners: the apps crop every project icon to a circle, so the corners never show. Pick a clear, medium-saturated colour that suits the project, for example near its color %s. On it, centre one simple flat mark that stands for what the project is, drawn in white with at most one more tone (a deeper shade of the background's hue) for small details. Keep the whole mark inside the central circle about 150 wide (x and y roughly 53 to 203) so the round crop never cuts it. Flat means solid fills only: no gradients, no shadows, no highlights, no 3D or folded-paper shading, no outline-only line art, no letters or text. Use only <path>, basic shapes, <g> and transforms: the command rejects <linearGradient>, <radialGradient>, <text>, <image>, <filter>, <mask> and <clipPath>. It must still read at 20 px.`

// ProjectInfo is what `queue project` prints: the project as people see it in
// the project list, and whether it still lacks a description or an icon.
type ProjectInfo struct {
	ID          string `json:"id"`
	Key         string `json:"key"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Repository  string `json:"repository,omitempty"`
	Color       string `json:"color"`
	HasIcon     bool   `json:"has_icon"`
	IconStyle   string `json:"icon_style"`
}

func ProjectInfoFor(p Project) ProjectInfo {
	return ProjectInfo{ID: p.ID, Key: p.Key, Name: p.Name, Description: p.Description, Repository: p.Repository,
		Color: p.Color, HasIcon: p.Icon != "" || isStarter(p), IconStyle: fmt.Sprintf(IconStyle, p.Color)}
}

// isStarter matches the desktop's Project::is_starter: a starter project
// without an icon shows Fennec's, so it doesn't need one drawn.
func isStarter(p Project) bool {
	return p.ID == StarterProjectID || strings.HasPrefix(p.ID, StarterProjectID+"-")
}

// SetProjectInfo sets the description and/or icon (a data URL) of the
// project, for the run working on request n. A nil value is left as it is.
// The description can't be emptied: only its owner clears it, in Settings.
func (s Store) SetProjectInfo(project string, n int, session, agent string, description, icon *string) (Project, error) {
	if !Agents[agent] || (description == nil && icon == nil) {
		return Project{}, ErrInvalid
	}
	unlock, err := s.lock()
	if err != nil {
		return Project{}, err
	}
	defer unlock()
	p, err := s.Project(project)
	if err != nil {
		return p, err
	}
	r, err := s.Request(project, n)
	if err != nil {
		return p, err
	}
	if session == "" || r.Session != session || r.Agent != agent {
		return p, ErrConflict
	}
	next := p
	if description != nil {
		d := strings.TrimSpace(*description)
		if d == "" || utf8.RuneCountInString(d) > maxDescription {
			return p, fmt.Errorf("%w: the description must be 1 to %d characters", ErrInvalid, maxDescription)
		}
		next.Description = d
	}
	if icon != nil {
		next.Icon = *icon
	}
	if err := validProject(next); err != nil {
		return p, err
	}
	if next.Description == p.Description && next.Icon == p.Icon {
		return p, nil
	}
	return next, s.commit(filepath.Join(s.projectDir(project), "project.json"), next)
}

// projectInfoNote tells the agent how to keep the project's description and
// icon, and asks it to fill in whichever is missing.
func projectInfoNote(p Project, r Request, command string) string {
	var missing []string
	if strings.TrimSpace(p.Description) == "" {
		missing = append(missing, "no description")
	}
	if p.Icon == "" && !isStarter(p) {
		missing = append(missing, "no icon")
	}
	describe := fmt.Sprintf("%s describe %s %d %s %s", command, p.ID, r.Number, r.Agent, r.Session)
	icon := fmt.Sprintf("%s icon %s %d %s %s <file.svg>", command, p.ID, r.Number, r.Agent, r.Session)
	if len(missing) == 0 {
		return fmt.Sprintf("Project info: when the person asks you to change this project's description or icon, `%s project %s` shows them, the commands and the icon style.\n", command, p.ID)
	}
	return fmt.Sprintf("Project info: this project has %s yet. People see the description and icon in the project list, and agents get the description as the queue instructions above. Once you understand what the project is, fill in what is missing:\nDescription (one or two plain sentences on what the project is, at most %d characters, in the language its owner writes in), on stdin:\n%s\nIcon, from an SVG file you write:\n%s\n%s\nAfterwards change them only when the person asks or the project clearly changed, and never rewrite a description its owner wrote unless asked. `%s project %s` shows the current ones.\n",
		strings.Join(missing, " and "), maxDescription, describe, icon, fmt.Sprintf(IconStyle, p.Color), command, p.ID)
}

// agentProjectCommand runs `queue project`, `queue describe` and
// `queue icon`. It reports whether args were one of them.
func agentProjectCommand(s Store, args []string, in io.Reader, w io.Writer) (bool, error) {
	out := json.NewEncoder(w).Encode
	switch {
	case len(args) == 2 && args[0] == "project":
		p, err := s.Project(args[1])
		if err != nil {
			return true, err
		}
		return true, out(ProjectInfoFor(p))
	case len(args) == 5 && args[0] == "describe", len(args) == 6 && args[0] == "icon":
	default:
		return false, nil
	}
	n, err := requestNumber(args[2])
	if err != nil {
		return true, err
	}
	var description, icon *string
	if args[0] == "describe" {
		b, err := io.ReadAll(io.LimitReader(in, maxBody+1))
		if err != nil {
			return true, err
		}
		text := string(b)
		description = &text
	} else {
		data, err := IconFromFile(args[5])
		if err != nil {
			return true, err
		}
		icon = &data
	}
	p, err := s.SetProjectInfo(args[1], n, args[4], args[3], description, icon)
	if errors.Is(err, ErrConflict) {
		return true, fmt.Errorf("this run no longer owns %s %d", args[1], n)
	}
	if err != nil {
		return true, err
	}
	return true, out(ProjectInfoFor(p))
}

// IconFromFile renders an agent's SVG icon file with RenderIcon.
func IconFromFile(path string) (string, error) {
	if !strings.EqualFold(strings.TrimSpace(path[max(0, len(path)-4):]), ".svg") {
		return "", errors.New("the icon must be an .svg file")
	}
	if RenderIcon == nil {
		return "", errors.New("this build of Fennec can't render icons")
	}
	return RenderIcon(path)
}

func requestNumber(arg string) (int, error) {
	var n int
	if _, err := fmt.Sscan(arg, &n); err != nil || n < 1 || fmt.Sprint(n) != arg {
		return 0, fmt.Errorf("invalid request number")
	}
	return n, nil
}
