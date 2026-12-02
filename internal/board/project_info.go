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
// person asks. The icon is a line glyph the agent draws (FEN-474,
// project_icon.go); RenderIcon turns its light and dark versions into the PNG
// data URLs the clients show.

// RenderIcon renders an SVG to a project icon data URL. fen and
// fennec-terminal set it (internal/projecticon); it is nil in the iPhone
// framework, which never runs agent commands.
var RenderIcon func(svg []byte) (string, error)

// maxDescription is the longest project description, in characters.
const maxDescription = 300

// iconStyle tells the agent how to draw a project icon (FEN-598 scheme A):
// a bold, rounded white silhouette on a vibrant solid circle; Fennec owns the
// palette, sizing, and rendering.
func iconStyle(p Project) string {
	return fmt.Sprintf(`Icon style (a bold, rounded white silhouette on a vibrant solid circle, like Fennec's other project icons): write only the foreground glyph as an SVG with viewBox="0 0 24 24", using filled, plump, rounded shapes (fill="currentColor", generous corner radii and smooth curves — not thin line art). For 1 to 3 clear interior cutouts (such as eyes, a screen, or a >_ prompt), use fill="background" (or fill="none" with stroke="background" and stroke-width around %s); do not use custom hex colours, gradients, shadows, text, or transforms. Fennec centres the glyph large (62%% of the round icon) in pure white on a saturated solid circle that reads crisply on both dark and light sidebars. Draw one simple, unmistakable object for the project filling about 19 to 20 of the 24 units so it still reads at 20 px. Use only <path>, <circle>, <ellipse>, <rect>, <line>, <polyline> and <polygon>, at most %d of them. Pick the colour that suits the project by adding its name after the file: %s (without one it is %s).`,
		ProjectIconCutoutStroke, watcherIconShapes, strings.Join(ProjectIconColorNames, ", "), DefaultIconColor(p.ID))
}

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
		Color: p.Color, HasIcon: p.Icon != "" || isStarter(p), IconStyle: iconStyle(p)}
}

// isStarter matches the desktop's Project::is_starter: a starter project
// without an icon shows Fennec's, so it doesn't need one drawn.
func isStarter(p Project) bool {
	return p.ID == StarterProjectID || strings.HasPrefix(p.ID, StarterProjectID+"-")
}

// SetProjectInfo sets the description and/or icon (data URLs: the light
// icon, and the dark one, which may be empty) of the project, for the run
// working on request n. A nil value is left as it is.
// The description can't be emptied: only its owner clears it, in Settings.
func (s Store) SetProjectInfo(project string, n int, session, agent string, description, icon, iconDark *string) (Project, error) {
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
		next.Icon, next.IconDark = *icon, ""
		if iconDark != nil {
			next.IconDark = *iconDark
		}
	}
	if err := validProject(next); err != nil {
		return p, err
	}
	if next.Description == p.Description && next.Icon == p.Icon && next.IconDark == p.IconDark {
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
	icon := fmt.Sprintf("%s icon %s %d %s %s <file.svg> <colour>", command, p.ID, r.Number, r.Agent, r.Session)
	if len(missing) == 0 {
		return fmt.Sprintf("Project info: when the person asks you to change this project's description or icon, `%s project %s` shows them, the commands and the icon style.\n", command, p.ID)
	}
	return fmt.Sprintf("Project info: this project has %s yet. People see the description and icon in the project list, and agents get the description as the queue instructions above. Once you understand what the project is, fill in what is missing:\nDescription (one or two plain sentences on what the project is, at most %d characters, in the language its owner writes in), on stdin:\n%s\nIcon, from an SVG file you write and a colour name:\n%s\n%s\nAfterwards change them only when the person asks or the project clearly changed, and never rewrite a description its owner wrote unless asked. `%s project %s` shows the current ones.\n",
		strings.Join(missing, " and "), maxDescription, describe, icon, iconStyle(p), command, p.ID)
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
	case len(args) == 5 && args[0] == "describe", (len(args) == 6 || len(args) == 7) && args[0] == "icon":
	default:
		return false, nil
	}
	n, err := requestNumber(args[2])
	if err != nil {
		return true, err
	}
	var description, icon, iconDark *string
	if args[0] == "describe" {
		b, err := io.ReadAll(io.LimitReader(in, maxBody+1))
		if err != nil {
			return true, err
		}
		text := string(b)
		description = &text
	} else {
		color := DefaultIconColor(args[1])
		if len(args) == 7 {
			color = args[6]
		}
		light, dark, err := IconFromFile(args[5], color)
		if err != nil {
			return true, err
		}
		icon, iconDark = &light, &dark
	}
	p, err := s.SetProjectInfo(args[1], n, args[4], args[3], description, icon, iconDark)
	if errors.Is(err, ErrConflict) {
		return true, fmt.Errorf("this run no longer owns %s %d", args[1], n)
	}
	if err != nil {
		return true, err
	}
	return true, out(ProjectInfoFor(p))
}

func requestNumber(arg string) (int, error) {
	var n int
	if _, err := fmt.Sscan(arg, &n); err != nil || n < 1 || fmt.Sprint(n) != arg {
		return 0, fmt.Errorf("invalid request number")
	}
	return n, nil
}
