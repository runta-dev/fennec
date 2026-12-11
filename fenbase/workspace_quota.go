package fenbase

import (
	"fmt"
	"io/fs"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// Harnesses write the workspace directly with their own file tools (FEN-1235),
// so the size checks that the old server-side write path made on every write
// now run here: at the end of every turn and every 30 seconds while a host
// runs. Exceeding the nominal quota or the 64 MiB physical headroom stops the
// host with an explicit error instead of refusing a single write.

func workspaceUsage(directory string) (int64, error) {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	var total int64
	err = fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		total += info.Size()
		return nil
	})
	return total, err
}

func (server *Server) workspaceOverLimit(workspace Workspace) string {
	directory := server.Store.WorkPath(workspace.ID)
	used, err := workspaceUsage(directory)
	if err != nil {
		return ""
	}
	if workspace.Quota > 0 && used > workspace.Quota {
		return fmt.Sprintf("workspace nominal quota exceeded (%d of %d bytes); free space, then start the session again", used, workspace.Quota)
	}
	var disk unix.Statfs_t
	if unix.Statfs(directory, &disk) == nil && uint64(disk.Bavail)*uint64(disk.Bsize) < 64<<20 {
		return "physical disk headroom exhausted; free space, then start the session again"
	}
	return ""
}

func (host *Host) enforceWorkspaceLimits() bool {
	workspace := host.server.Store.Snapshot().Workspaces[host.session.Workspace]
	reason := host.server.workspaceOverLimit(workspace)
	if reason == "" {
		return true
	}
	host.server.Store.AppendEvent(host.session, "session.error", map[string]string{"message": reason})
	host.Stop()
	return false
}

func (host *Host) watchWorkspaceLimits() {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-host.done:
			return
		case <-ticker.C:
			if !host.enforceWorkspaceLimits() {
				return
			}
		}
	}
}
