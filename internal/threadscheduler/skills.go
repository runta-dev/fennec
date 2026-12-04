package threadscheduler

import (
	"bufio"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"fennec/internal/board"
)

// FEN-260: typing `$` in the New Request box lists the skills the picked
// agent can load on this computer. The list comes from the same folders the
// agents read their skills from: the agent's own config dir (the cloud runs
// them with CLAUDE_CONFIG_DIR / CODEX_HOME under ~/.local/fennec/native), the
// user's shared ~/.agents/skills, installed Claude plugins, and the project's
// checkout under ~/repos/<owner>/<name>.
func init() { board.Skills = agentSkills }

type skill struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// Where it comes from: "project", "user", "plugin" or "built-in".
	Source string `json:"source"`
}

// Folders deeper than this under a skills root are not searched.
const skillDepth = 4

// Lines of front matter read before giving up on a SKILL.md.
const skillHeadLines = 40

type skillRoot struct {
	dir    string
	source string
	// plugin: the folder holds plugins (<marketplace>/<plugin>/<version>/skills/…)
	// and their skills are named "<plugin>:<skill>".
	plugin bool
}

func skillRoots(home, agent string, p board.Project) []skillRoot {
	native := filepath.Join(home, ".local/fennec/native")
	roots := []skillRoot{}
	if repo := projectCheckout(home, p.Repository); repo != "" {
		roots = append(roots, skillRoot{dir: filepath.Join(repo, ".agent/skills"), source: "project"})
		switch agent {
		case "claude":
			roots = append(roots, skillRoot{dir: filepath.Join(repo, ".claude/skills"), source: "project"})
		default:
			roots = append(roots, skillRoot{dir: filepath.Join(repo, ".agents/skills"), source: "project"})
		}
	}
	switch agent {
	case "claude":
		roots = append(roots,
			skillRoot{dir: filepath.Join(native, "claude/skills"), source: "user"},
			skillRoot{dir: filepath.Join(home, ".claude/skills"), source: "user"},
			skillRoot{dir: filepath.Join(native, "claude/plugins/cache"), source: "plugin", plugin: true},
		)
	case "codex":
		roots = append(roots,
			skillRoot{dir: filepath.Join(native, "codex/skills"), source: "user"},
			skillRoot{dir: filepath.Join(home, ".codex/skills"), source: "user"},
		)
	default:
		roots = append(roots, skillRoot{dir: filepath.Join(native, agent, "skills"), source: "user"})
	}
	return append(roots, skillRoot{dir: filepath.Join(home, ".agents/skills"), source: "user"})
}

// projectCheckout is the shared cloud checkout of a project's repository
// ("owner/name", "github.com/owner/name" or a URL), or "" when there is none.
func projectCheckout(home, repository string) string {
	r := strings.TrimSpace(repository)
	r = strings.TrimSuffix(strings.TrimSuffix(r, "/"), ".git")
	if i := strings.Index(r, "://"); i >= 0 {
		r = r[i+3:]
	}
	r = strings.TrimPrefix(r, "git@")
	r = strings.ReplaceAll(r, ":", "/")
	parts := strings.Split(r, "/")
	if len(parts) < 2 {
		return ""
	}
	owner, name := parts[len(parts)-2], parts[len(parts)-1]
	if owner == "" || name == "" || strings.HasPrefix(owner, ".") || strings.HasPrefix(name, ".") {
		return ""
	}
	dir := filepath.Join(home, "repos", owner, name)
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return ""
	}
	return dir
}

func agentSkills(ctx context.Context, home, agent string, p board.Project) any {
	seen := map[string]bool{}
	out := []skill{}
	dir := projectCheckout(home, p.Repository)
	if dir == "" {
		dir = home
	} else {
		for _, entry := range readSkills(skillRoot{dir: filepath.Join(dir, ".agent/skills"), source: "project"}) {
			if !seen[entry.Name] {
				seen[entry.Name] = true
				out = append(out, entry)
			}
		}
	}
	if listed, ok := listedSkills(ctx, home, agent, dir); ok {
		for _, s := range listed {
			if validSkillName(s.Name) && !seen[s.Name] {
				seen[s.Name] = true
				out = append(out, s)
			}
		}
		sortSkills(out)
		return out
	}
	for _, root := range skillRoots(home, agent, p) {
		if ctx.Err() != nil {
			break
		}
		for _, s := range readSkills(root) {
			if !seen[s.Name] {
				seen[s.Name] = true
				out = append(out, s)
			}
		}
	}
	sortSkills(out)
	return out
}

// sortSkills orders the list like Codex's `$` menu: the project's own skills,
// then the user's, plugins', and the agent's built-in ones, by name in each.
func sortSkills(out []skill) {
	rank := map[string]int{"project": 0, "user": 1, "plugin": 2, "built-in": 3}
	sort.SliceStable(out, func(i, j int) bool {
		if a, b := rank[out[i].Source], rank[out[j].Source]; a != b {
			return a < b
		}
		return out[i].Name < out[j].Name
	})
}

func readSkills(root skillRoot) []skill {
	base := filepath.Clean(root.dir)
	depth := skillDepth
	if root.plugin {
		depth += 4
	}
	out := []skill{}
	filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(base, path)
		if d.IsDir() {
			if rel != "." && strings.Count(rel, string(filepath.Separator)) >= depth {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Name() != "SKILL.md" {
			return nil
		}
		dir := filepath.Dir(path)
		name, description := skillHead(path)
		if name == "" {
			name = filepath.Base(dir)
		}
		if root.plugin {
			plugin := pluginName(rel)
			if plugin == "" {
				return nil
			}
			name = plugin + ":" + name
		}
		if !validSkillName(name) {
			return nil
		}
		out = append(out, skill{Name: name, Description: description, Source: root.source})
		return nil
	})
	return out
}

// pluginName reads "<marketplace>/<plugin>/<version>/skills/<skill>/SKILL.md".
func pluginName(rel string) string {
	parts := strings.Split(filepath.ToSlash(rel), "/")
	for i, part := range parts {
		if part == "skills" && i >= 2 {
			return parts[1]
		}
	}
	return ""
}

func validSkillName(name string) bool {
	if name == "" || len(name) > 100 {
		return false
	}
	for _, c := range name {
		ok := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("-_:.", c)
		if !ok {
			return false
		}
	}
	return true
}

// skillHead reads name and description from a SKILL.md's YAML front matter.
func skillHead(path string) (name, description string) {
	f, err := os.Open(path)
	if err != nil {
		return "", ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 4096), 64*1024)
	if !sc.Scan() || strings.TrimSpace(sc.Text()) != "---" {
		return "", ""
	}
	for i := 0; i < skillHeadLines && sc.Scan(); i++ {
		line := sc.Text()
		if strings.TrimSpace(line) == "---" {
			break
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok || strings.HasPrefix(key, " ") {
			continue
		}
		value = strings.Trim(strings.TrimSpace(value), `"'`)
		switch strings.TrimSpace(key) {
		case "name":
			name = value
		case "description":
			if value != "|" && value != ">" {
				description = value
			}
		}
	}
	if r := []rune(description); len(r) > 200 {
		description = string(r[:200]) + "…"
	}
	return name, description
}
