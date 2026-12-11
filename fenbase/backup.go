package fenbase

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fennec/internal/cloudarchive"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/klauspost/compress/zstd"
	"golang.org/x/sys/unix"
)

var backupMethods = []string{"backup.create", "backup.list", "backup.inspect", "backup.restore"}

const (
	backupFormat        = "fenbase-workspace-backup"
	backupVersion       = 1
	maxBackupEntryBytes = 64 << 20
)

type BackupManifest struct {
	Format      string                 `json:"format"`
	Version     int                    `json:"version"`
	ID          string                 `json:"id"`
	Workspace   string                 `json:"workspace"`
	Created     time.Time              `json:"created"`
	Sessions    int                    `json:"sessions"`
	WorkFiles   int                    `json:"work_files,omitempty"`
	Board       *cloudarchive.Manifest `json:"board,omitempty"`
	Checksums   map[string]string      `json:"checksums,omitempty"`
	SizeBytes   int64                  `json:"size_bytes,omitempty"`
	ArchiveHash string                 `json:"archive_hash,omitempty"`
}

type backupEntry struct {
	name string
	data []byte
	mode int64
}

func (server *Server) backupOperation(connection *peer, workspace Workspace, message Message) (any, error) {
	if _, err := server.authorize(connection, workspace.ID); err != nil {
		return nil, err
	}
	var input struct {
		ID string `json:"id"`
	}
	if len(message.Data) > 0 {
		if err := json.Unmarshal(message.Data, &input); err != nil {
			return nil, err
		}
	}
	switch message.Type {
	case "backup.create":
		if connection.user.ID != workspace.Owner {
			return nil, errors.New("workspace owner required to create backups")
		}
		return server.createBackup(connection, workspace)
	case "backup.list":
		return server.listBackups(workspace)
	case "backup.inspect":
		if !validBackupID(input.ID) {
			return nil, errors.New("invalid backup id")
		}
		return server.inspectBackup(workspace, input.ID)
	case "backup.restore":
		if connection.user.ID != workspace.Owner {
			return nil, errors.New("workspace owner required to restore backups")
		}
		if !validBackupID(input.ID) {
			return nil, errors.New("invalid backup id")
		}
		return server.restoreBackup(connection, workspace, input.ID)
	default:
		return nil, errors.New("unknown backup operation")
	}
}

func validBackupID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, r := range id {
		if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-') {
			return false
		}
	}
	return true
}

func (server *Server) backupFilePath(workspaceID, id string) string {
	return filepath.Join(server.Store.BackupPath(workspaceID), id+".fenarchive")
}

func (server *Server) createBackup(connection *peer, workspace Workspace) (BackupManifest, error) {
	lock := server.workspaceLock("backup/" + workspace.ID)
	lock.Lock()
	defer lock.Unlock()

	service, err := server.service(connection.user.ID, workspace.ID)
	if err != nil {
		return BackupManifest{}, err
	}
	dir := server.Store.BackupPath(workspace.ID)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return BackupManifest{}, err
	}

	id := uuid.NewString()
	now := time.Now().UTC()
	manifest := BackupManifest{
		Format:    backupFormat,
		Version:   backupVersion,
		ID:        id,
		Workspace: workspace.ID,
		Created:   now,
		Checksums: map[string]string{},
	}

	var boardBuf bytes.Buffer
	boardLock := server.workspaceLock("board/" + workspace.ID)
	workLock := server.workspaceLock(workspace.ID)
	boardLock.Lock()
	workLock.Lock()

	boardRoot := filepath.Join(service.Scope.Storage, "board")
	if _, statErr := os.Stat(boardRoot); statErr == nil {
		boardManifest, _, err := cloudarchive.Export(context.Background(), service.Scope.Home, cloudarchive.Options{
			BoardRoot: boardRoot,
			Sessions:  false,
		}, &boardBuf)
		if err != nil {
			workLock.Unlock()
			boardLock.Unlock()
			return BackupManifest{}, fmt.Errorf("export board archive: %w", err)
		}
		manifest.Board = &boardManifest
	}

	workEntries, err := readWorkspaceBackupFiles(server.Store.WorkPath(workspace.ID))
	if err != nil {
		workLock.Unlock()
		boardLock.Unlock()
		return BackupManifest{}, fmt.Errorf("snapshot workspace files: %w", err)
	}

	sessions, trajectories, err := server.Store.SnapshotWorkspaceSessions(workspace.ID)
	workLock.Unlock()
	boardLock.Unlock()
	if err != nil {
		return BackupManifest{}, fmt.Errorf("snapshot workspace sessions: %w", err)
	}
	manifest.Sessions = len(sessions)
	manifest.WorkFiles = len(workEntries)

	entries := []backupEntry{}
	if boardBuf.Len() > 0 {
		entries = append(entries, backupEntry{name: "board.fenarchive", data: boardBuf.Bytes(), mode: 0600})
	}
	sessionsJSON, err := json.MarshalIndent(sessions, "", "  ")
	if err != nil {
		return BackupManifest{}, err
	}
	entries = append(entries, backupEntry{name: "sessions.json", data: sessionsJSON, mode: 0600})

	for _, session := range sessions {
		if data, ok := trajectories[session.ID]; ok {
			entries = append(entries, backupEntry{name: "trajectories/" + session.ID + ".log", data: data, mode: 0600})
		}
	}
	entries = append(entries, workEntries...)

	for _, e := range entries {
		sum := sha256.Sum256(e.data)
		manifest.Checksums[e.name] = hex.EncodeToString(sum[:])
	}

	manifestJSON, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return BackupManifest{}, err
	}

	target := server.backupFilePath(workspace.ID, id)
	tmp := target + ".tmp"
	file, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return BackupManifest{}, err
	}
	hasher := sha256.New()
	encoder, err := zstd.NewWriter(io.MultiWriter(file, hasher), zstd.WithEncoderLevel(zstd.SpeedDefault))
	if err != nil {
		file.Close()
		os.Remove(tmp)
		return BackupManifest{}, err
	}
	tw := tar.NewWriter(encoder)
	writeEntry := func(name string, data []byte, mode int64) error {
		if mode == 0 {
			mode = 0600
		}
		if err := tw.WriteHeader(&tar.Header{
			Name:     name,
			Mode:     mode & 0777,
			Size:     int64(len(data)),
			ModTime:  now,
			Typeflag: tar.TypeReg,
		}); err != nil {
			return err
		}
		_, err := tw.Write(data)
		return err
	}
	if err := writeEntry("manifest.json", manifestJSON, 0600); err != nil {
		tw.Close()
		encoder.Close()
		file.Close()
		os.Remove(tmp)
		return BackupManifest{}, err
	}
	for _, e := range entries {
		if err := writeEntry(e.name, e.data, e.mode); err != nil {
			tw.Close()
			encoder.Close()
			file.Close()
			os.Remove(tmp)
			return BackupManifest{}, err
		}
	}
	if err := tw.Close(); err != nil {
		encoder.Close()
		file.Close()
		os.Remove(tmp)
		return BackupManifest{}, err
	}
	if err := encoder.Close(); err != nil {
		file.Close()
		os.Remove(tmp)
		return BackupManifest{}, err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		os.Remove(tmp)
		return BackupManifest{}, err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		os.Remove(tmp)
		return BackupManifest{}, err
	}
	if err := file.Close(); err != nil {
		os.Remove(tmp)
		return BackupManifest{}, err
	}
	if err := os.Rename(tmp, target); err != nil {
		os.Remove(tmp)
		return BackupManifest{}, err
	}
	manifest.SizeBytes = info.Size()
	manifest.ArchiveHash = hex.EncodeToString(hasher.Sum(nil))
	return manifest, nil
}

func (server *Server) listBackups(workspace Workspace) ([]BackupManifest, error) {
	dir := server.Store.BackupPath(workspace.ID)
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return []BackupManifest{}, nil
	}
	if err != nil {
		return nil, err
	}
	list := []BackupManifest{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".fenarchive") {
			continue
		}
		id := strings.TrimSuffix(entry.Name(), ".fenarchive")
		if !validBackupID(id) {
			continue
		}
		if manifest, err := server.inspectBackup(workspace, id); err == nil {
			list = append(list, manifest)
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Created.After(list[j].Created) })
	return list, nil
}

func (server *Server) inspectBackup(workspace Workspace, id string) (BackupManifest, error) {
	path := server.backupFilePath(workspace.ID, id)
	file, err := os.Open(path)
	if err != nil {
		return BackupManifest{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return BackupManifest{}, err
	}
	decoder, err := zstd.NewReader(file, zstd.WithDecoderConcurrency(1))
	if err != nil {
		return BackupManifest{}, err
	}
	defer decoder.Close()
	reader := tar.NewReader(decoder)
	header, err := reader.Next()
	if err != nil || header.Name != "manifest.json" || header.Size > 4<<20 {
		return BackupManifest{}, errors.New("invalid backup archive")
	}
	var manifest BackupManifest
	if err := json.NewDecoder(io.LimitReader(reader, 4<<20)).Decode(&manifest); err != nil {
		return BackupManifest{}, errors.New("invalid backup manifest")
	}
	if manifest.Format != backupFormat || manifest.Version != backupVersion || manifest.Workspace != workspace.ID {
		return BackupManifest{}, errors.New("backup does not match this workspace")
	}
	manifest.SizeBytes = info.Size()
	return manifest, nil
}

func (server *Server) restoreBackup(connection *peer, workspace Workspace, id string) (map[string]any, error) {
	lock := server.workspaceLock("backup/" + workspace.ID)
	lock.Lock()
	defer lock.Unlock()

	service, err := server.service(connection.user.ID, workspace.ID)
	if err != nil {
		return nil, err
	}
	path := server.backupFilePath(workspace.ID, id)
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	decoder, err := zstd.NewReader(file, zstd.WithDecoderConcurrency(1))
	if err != nil {
		return nil, err
	}
	defer decoder.Close()
	reader := tar.NewReader(decoder)

	var manifest *BackupManifest
	files := map[string][]byte{}
	modes := map[string]int64{}
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, errors.New("corrupt backup archive")
		}
		if header.Typeflag != tar.TypeReg || header.Size < 0 || header.Size > maxBackupEntryBytes {
			return nil, errors.New("invalid backup entry")
		}
		data, err := io.ReadAll(io.LimitReader(reader, header.Size+1))
		if err != nil || int64(len(data)) != header.Size {
			return nil, errors.New("truncated backup entry")
		}
		if header.Name == "manifest.json" {
			var parsed BackupManifest
			if err := json.Unmarshal(data, &parsed); err != nil {
				return nil, errors.New("invalid backup manifest")
			}
			manifest = &parsed
			continue
		}
		files[header.Name] = data
		modes[header.Name] = header.Mode
	}
	if manifest == nil || manifest.Format != backupFormat || manifest.Version != backupVersion || manifest.Workspace != workspace.ID {
		return nil, errors.New("backup does not match this workspace")
	}
	if len(files) != len(manifest.Checksums) {
		return nil, errors.New("backup checksum mismatch")
	}
	workEntries := []backupEntry{}
	for name, expected := range manifest.Checksums {
		data, ok := files[name]
		if !ok {
			return nil, errors.New("backup missing expected entry")
		}
		sum := sha256.Sum256(data)
		if hex.EncodeToString(sum[:]) != expected {
			return nil, errors.New("backup checksum verification failed")
		}
		if strings.HasPrefix(name, "work/") {
			rel := strings.TrimPrefix(name, "work/")
			if err := safeRelative(rel); err != nil {
				return nil, errors.New("invalid workspace file path in backup")
			}
			workEntries = append(workEntries, backupEntry{name: rel, data: data, mode: modes[name]})
		}
	}
	sort.Slice(workEntries, func(i, j int) bool { return workEntries[i].name < workEntries[j].name })

	if boardData, ok := files["board.fenarchive"]; ok {
		if _, err := cloudarchive.Inspect(bytes.NewReader(boardData)); err != nil {
			return nil, fmt.Errorf("invalid embedded board archive: %w", err)
		}
	}

	var sessions []Session
	if raw, ok := files["sessions.json"]; ok {
		if err := json.Unmarshal(raw, &sessions); err != nil {
			return nil, errors.New("invalid sessions metadata in backup")
		}
	}

	boardLock := server.workspaceLock("board/" + workspace.ID)
	workLock := server.workspaceLock(workspace.ID)
	boardLock.Lock()
	defer boardLock.Unlock()
	workLock.Lock()
	defer workLock.Unlock()

	var boardResult *cloudarchive.Result
	if boardData, ok := files["board.fenarchive"]; ok {
		res, err := cloudarchive.ImportWithOptions(context.Background(), service.Scope.Home, cloudarchive.ImportOptions{
			BoardRoot: filepath.Join(service.Scope.Storage, "board"),
		}, bytes.NewReader(boardData))
		if err != nil {
			return nil, fmt.Errorf("restore board archive: %w", err)
		}
		boardResult = &res
	}

	restoredWorkFiles, existingWorkFiles, err := restoreWorkspaceBackupFiles(server.Store.WorkPath(workspace.ID), workspace.Quota, workEntries)
	if err != nil {
		return nil, fmt.Errorf("restore workspace files: %w", err)
	}

	restoredSessions := 0
	skippedSessions := 0
	for _, session := range sessions {
		if session.Workspace != workspace.ID {
			continue
		}
		if _, exists := server.Store.Snapshot().Sessions[session.ID]; exists {
			skippedSessions++
			continue
		}
		if session.State == "running" || session.State == "starting" {
			session.State = "stopped"
			session.Error = ""
		}
		// Backups intentionally exclude sessions/<id>/home/ to keep credentials out
		// of archives; clear NativeID so session.start starts a fresh native thread
		// while preserving the restored Fenbase trajectory history.
		session.NativeID = ""
		if logData, ok := files["trajectories/"+session.ID+".log"]; ok {
			sessionDir := server.Store.SessionPath(workspace.ID, session.ID)
			if err := os.MkdirAll(sessionDir, 0700); err != nil {
				return nil, err
			}
			logPath := filepath.Join(sessionDir, "trajectory.log")
			if err := os.WriteFile(logPath, logData, 0600); err != nil {
				return nil, err
			}
			server.Store.ResetSessionCache(session.ID)
		}
		if err := server.Store.Update(func(state *State) error {
			if _, exists := state.Sessions[session.ID]; exists {
				return nil
			}
			state.Sessions[session.ID] = session
			return nil
		}); err != nil {
			return nil, err
		}
		restoredSessions++
	}
	return map[string]any{
		"backup_id":           manifest.ID,
		"board":               boardResult,
		"sessions_restored":   restoredSessions,
		"sessions_existing":   skippedSessions,
		"work_files_restored": restoredWorkFiles,
		"work_files_existing": existingWorkFiles,
	}, nil
}

func readWorkspaceBackupFiles(workDir string) ([]backupEntry, error) {
	if _, err := os.Stat(workDir); os.IsNotExist(err) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(workDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	entries := []backupEntry{}
	err = fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		if err := safeRelative(name); err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("unsupported non-regular workspace entry: %s", name)
		}
		if len(entries) >= MaxManifestFiles {
			return errors.New("workspace manifest limit exceeded")
		}
		file, err := root.OpenFile(name, os.O_RDONLY|unix.O_NOFOLLOW, 0)
		if err != nil {
			return err
		}
		data, err := io.ReadAll(io.LimitReader(file, maxBackupEntryBytes+1))
		file.Close()
		if err != nil {
			return err
		}
		if int64(len(data)) > maxBackupEntryBytes {
			return fmt.Errorf("workspace file exceeds backup entry limit: %s", name)
		}
		mode := int64(info.Mode().Perm())
		if mode == 0 {
			mode = 0600
		}
		entries = append(entries, backupEntry{name: "work/" + name, data: data, mode: mode})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].name < entries[j].name })
	return entries, nil
}

func restoreWorkspaceBackupFiles(workDir string, quota int64, entries []backupEntry) (int, int, error) {
	if len(entries) == 0 {
		return 0, 0, nil
	}
	if err := os.MkdirAll(workDir, 0700); err != nil {
		return 0, 0, err
	}
	_, used, err := manifest(workDir)
	if err != nil {
		return 0, 0, err
	}
	root, err := os.OpenRoot(workDir)
	if err != nil {
		return 0, 0, err
	}
	defer root.Close()

	restored := 0
	existing := 0
	for _, entry := range entries {
		if err := safeRelative(entry.name); err != nil {
			return restored, existing, err
		}
		wantMode := fs.FileMode(entry.mode & 0777)
		if wantMode == 0 {
			wantMode = 0600
		}
		var before int64
		current, err := root.OpenFile(entry.name, os.O_RDONLY|unix.O_NOFOLLOW, 0)
		if err == nil {
			info, statErr := current.Stat()
			if statErr != nil {
				current.Close()
				return restored, existing, statErr
			}
			if !info.Mode().IsRegular() {
				current.Close()
				return restored, existing, fmt.Errorf("not a regular file: %s", entry.name)
			}
			hash := sha256.New()
			before, err = io.Copy(hash, current)
			current.Close()
			if err != nil {
				return restored, existing, err
			}
			if hex.EncodeToString(hash.Sum(nil)) == digest(entry.data) && info.Mode().Perm() == wantMode {
				existing++
				continue
			}
		} else if !os.IsNotExist(err) {
			return restored, existing, err
		}

		nextUsed := used - before + int64(len(entry.data))
		if quota > 0 && nextUsed > quota {
			return restored, existing, errors.New("workspace nominal quota exceeded")
		}
		var disk unix.Statfs_t
		if err := unix.Statfs(workDir, &disk); err != nil {
			return restored, existing, err
		}
		if uint64(disk.Bavail)*uint64(disk.Bsize) < uint64(len(entry.data))+(64<<20) {
			return restored, existing, errors.New("physical disk headroom exhausted")
		}
		parent := path.Dir(entry.name)
		if err := root.MkdirAll(parent, 0700); err != nil {
			return restored, existing, err
		}
		temporary := path.Join(parent, ".fenbase-"+randomToken())
		file, err := root.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return restored, existing, err
		}
		_, err = file.Write(entry.data)
		if err == nil {
			err = file.Sync()
		}
		closeErr := file.Close()
		if err == nil {
			err = closeErr
		}
		if err != nil {
			root.Remove(temporary)
			return restored, existing, err
		}
		if err := root.Chmod(temporary, wantMode); err != nil {
			root.Remove(temporary)
			return restored, existing, err
		}
		if err := root.Rename(temporary, entry.name); err != nil {
			root.Remove(temporary)
			return restored, existing, err
		}
		if err := syncDirectory(filepath.Join(workDir, filepath.FromSlash(parent))); err != nil {
			return restored, existing, err
		}
		used = nextUsed
		restored++
	}
	return restored, existing, nil
}
