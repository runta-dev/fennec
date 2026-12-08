package diskguard

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ~/.fen is protected as a whole, so a finished thread's downloaded models or
// virtualenvs stayed forever: FEN-1248 left 5.9 GB of Hugging Face cache in its
// workspace folder and the full disk failed the nightly BYOC job (FEN-1251).
// TrimFinishedThreadCaches removes only directories that declare themselves
// caches with a CACHEDIR.TAG (https://bford.info/cachedir/), and only inside
// the workspace folder or session folder of a thread that is done. Source,
// session records and everything untagged stay.

// cacheDirTagSignature starts every valid CACHEDIR.TAG.
var cacheDirTagSignature = []byte("Signature: 8a477f597d28d172789f06886806bc55")

// finishedThreadCacheAge is how long a tagged cache must be untouched.
const finishedThreadCacheAge = time.Hour

// finishedThreadCacheDepth bounds the walk below a thread folder.
const finishedThreadCacheDepth = 8

func hasCacheDirTag(dir string) bool {
	f, err := os.Open(filepath.Join(dir, "CACHEDIR.TAG"))
	if err != nil {
		return false
	}
	defer f.Close()
	head := make([]byte, len(cacheDirTagSignature))
	n, _ := f.Read(head)
	return bytes.Equal(head[:n], cacheDirTagSignature)
}

// loadSessionStatuses maps a session ID to the statuses of every request that
// ran in it.
func loadSessionStatuses(home string) map[string][]string {
	out := map[string][]string{}
	projects, err := os.ReadDir(filepath.Join(home, ".fen", "board", "projects"))
	if err != nil {
		return out
	}
	for _, p := range projects {
		if !p.IsDir() {
			continue
		}
		dir := filepath.Join(home, ".fen", "board", "projects", p.Name(), "requests")
		files, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, f := range files {
			if f.IsDir() || !strings.HasSuffix(f.Name(), ".json") {
				continue
			}
			raw, err := os.ReadFile(filepath.Join(dir, f.Name()))
			if err != nil {
				continue
			}
			var req struct {
				Status  string `json:"status"`
				Session string `json:"session"`
				Runs    []struct {
					ID      string `json:"id"`
					Session string `json:"session"`
				} `json:"runs"`
			}
			if json.Unmarshal(raw, &req) != nil {
				continue
			}
			status := strings.ToLower(strings.TrimSpace(req.Status))
			seen := map[string]bool{}
			add := func(id string) {
				if id = strings.TrimSpace(id); id != "" && !seen[id] {
					seen[id] = true
					out[id] = append(out[id], status)
				}
			}
			add(req.Session)
			for _, run := range req.Runs {
				add(run.Session)
				add(run.ID)
			}
		}
	}
	return out
}

// finishedThreadFolders lists the folders under ~/.fen that belong only to
// done threads: ~/.fen/workspaces/<workspace>/<folder named for the thread>
// and ~/.fen/<session> whose every request is finished.
func finishedThreadFolders(home string, statuses map[RequestKey]string) []string {
	root := filepath.Join(home, ".fen")
	var out []string
	workspaces, _ := os.ReadDir(filepath.Join(root, "workspaces"))
	for _, ws := range workspaces {
		if !ws.IsDir() {
			continue
		}
		entries, _ := os.ReadDir(filepath.Join(root, "workspaces", ws.Name()))
		for _, e := range entries {
			if !e.IsDir() || e.Type()&os.ModeSymlink != 0 {
				continue
			}
			if _, status, ok := MatchRequestStatus(e.Name(), statuses); ok && isFinishedStatus(status) {
				out = append(out, filepath.Join(root, "workspaces", ws.Name(), e.Name()))
			}
		}
	}
	sessions := loadSessionStatuses(home)
	entries, _ := os.ReadDir(root)
	for _, e := range entries {
		if !e.IsDir() || e.Type()&os.ModeSymlink != 0 {
			continue
		}
		list, ok := sessions[e.Name()]
		if !ok || len(list) == 0 {
			continue
		}
		finished := true
		for _, status := range list {
			if !isFinishedStatus(status) {
				finished = false
				break
			}
		}
		if finished {
			out = append(out, filepath.Join(root, e.Name()))
		}
	}
	return out
}

// isFinishedThreadCache confirms a candidate is strictly inside one of the
// finished thread folders and is not a protected path other than ~/.fen.
func isFinishedThreadCache(path string, folders []string) bool {
	clean := filepath.Clean(path)
	for _, folder := range folders {
		if strings.HasPrefix(clean, filepath.Clean(folder)+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// enclosingRepo returns the nearest directory between path and folder that
// holds a .git entry, or "".
func enclosingRepo(path, folder string) string {
	folder = filepath.Clean(folder)
	for dir := filepath.Dir(filepath.Clean(path)); ; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
		if dir == folder || len(dir) <= len(folder) {
			return ""
		}
	}
}

// TrimFinishedThreadCaches removes CACHEDIR.TAG directories of done threads
// that no process uses and nothing wrote to within finishedThreadCacheAge.
// A cache inside a git checkout with uncommitted changes is kept.
func TrimFinishedThreadCaches(ctx context.Context, cfg Config, statuses map[RequestKey]string, activePaths []string) StepResult {
	cfg = cfg.withDefaults()
	res := StepResult{Name: "finished_thread_caches"}
	now := cfg.Now()
	folders := finishedThreadFolders(cfg.Home, statuses)
	clean := map[string]bool{}
	repoClean := func(repo string) bool {
		if ok, seen := clean[repo]; seen {
			return ok
		}
		out, err := cfg.RunCmd(ctx, "git", "-C", repo, "status", "--porcelain")
		ok := err == nil && strings.TrimSpace(out) == ""
		clean[repo] = ok
		return ok
	}
	for _, folder := range folders {
		base := strings.Count(filepath.Clean(folder), string(filepath.Separator))
		_ = filepath.WalkDir(folder, func(path string, d fs.DirEntry, err error) error {
			if err != nil || !d.IsDir() {
				return nil
			}
			if d.Type()&os.ModeSymlink != 0 || d.Name() == ".git" {
				return filepath.SkipDir
			}
			if strings.Count(path, string(filepath.Separator))-base > finishedThreadCacheDepth {
				return filepath.SkipDir
			}
			if path == folder || !hasCacheDirTag(path) {
				return nil
			}
			// A tagged directory is one cache: removed whole or kept whole.
			if repo := enclosingRepo(path, folder); repo != "" && !repoClean(repo) {
				res.Details = append(res.Details, "kept (uncommitted changes in "+repo+") "+path)
				return filepath.SkipDir
			}
			if !isFinishedThreadCache(path, folders) || pathInUse(path, activePaths) || now.Sub(newestModTime(path)) < finishedThreadCacheAge {
				res.Details = append(res.Details, "kept "+path)
				return filepath.SkipDir
			}
			size := dirSize(path)
			if !cfg.DryRun {
				if err := os.RemoveAll(path); err != nil {
					res.Details = append(res.Details, "failed "+path+": "+err.Error())
					return filepath.SkipDir
				}
			}
			res.Removed++
			res.FreedBytes += size
			res.Details = append(res.Details, "removed "+path)
			return filepath.SkipDir
		})
	}
	return res
}
