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
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/klauspost/compress/zstd"
)

var backupMethods = []string{"backup.create", "backup.list", "backup.inspect", "backup.restore"}

const (
	backupFormat  = "fenbase-workspace-backup"
	backupVersion = 1
)

type BackupManifest struct {
	Format      string                 `json:"format"`
	Version     int                    `json:"version"`
	ID          string                 `json:"id"`
	Workspace   string                 `json:"workspace"`
	Created     time.Time              `json:"created"`
	Sessions    int                    `json:"sessions"`
	Board       *cloudarchive.Manifest `json:"board,omitempty"`
	Checksums   map[string]string      `json:"checksums,omitempty"`
	SizeBytes   int64                  `json:"size_bytes,omitempty"`
	ArchiveHash string                 `json:"archive_hash,omitempty"`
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
	boardRoot := filepath.Join(service.Scope.Storage, "board")
	if _, statErr := os.Stat(boardRoot); statErr == nil {
		boardManifest, _, err := cloudarchive.Export(context.Background(), service.Scope.Home, cloudarchive.Options{
			BoardRoot: boardRoot,
			Sessions:  false,
		}, &boardBuf)
		if err != nil {
			return BackupManifest{}, fmt.Errorf("export board archive: %w", err)
		}
		manifest.Board = &boardManifest
	}

	state := server.Store.Snapshot()
	sessions := []Session{}
	for _, session := range state.Sessions {
		if session.Workspace == workspace.ID {
			sessions = append(sessions, session)
		}
	}
	sort.Slice(sessions, func(i, j int) bool { return sessions[i].ID < sessions[j].ID })
	manifest.Sessions = len(sessions)

	type entry struct {
		name string
		data []byte
	}
	entries := []entry{}
	if boardBuf.Len() > 0 {
		entries = append(entries, entry{"board.fenarchive", boardBuf.Bytes()})
	}
	sessionsJSON, err := json.MarshalIndent(sessions, "", "  ")
	if err != nil {
		return BackupManifest{}, err
	}
	entries = append(entries, entry{"sessions.json", sessionsJSON})

	for _, session := range sessions {
		logPath := filepath.Join(server.Store.SessionPath(workspace.ID, session.ID), "trajectory.log")
		data, err := os.ReadFile(logPath)
		if err == nil {
			entries = append(entries, entry{"trajectories/" + session.ID + ".log", data})
		}
	}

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
	writeEntry := func(name string, data []byte) error {
		if err := tw.WriteHeader(&tar.Header{
			Name:     name,
			Mode:     0600,
			Size:     int64(len(data)),
			ModTime:  now,
			Typeflag: tar.TypeReg,
		}); err != nil {
			return err
		}
		_, err := tw.Write(data)
		return err
	}
	if err := writeEntry("manifest.json", manifestJSON); err != nil {
		tw.Close()
		encoder.Close()
		file.Close()
		os.Remove(tmp)
		return BackupManifest{}, err
	}
	for _, e := range entries {
		if err := writeEntry(e.name, e.data); err != nil {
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
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, errors.New("corrupt backup archive")
		}
		if header.Typeflag != tar.TypeReg || header.Size < 0 || header.Size > 64<<20 {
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
	}
	if manifest == nil || manifest.Format != backupFormat || manifest.Version != backupVersion || manifest.Workspace != workspace.ID {
		return nil, errors.New("backup does not match this workspace")
	}
	if len(files) != len(manifest.Checksums) {
		return nil, errors.New("backup checksum mismatch")
	}
	for name, expected := range manifest.Checksums {
		data, ok := files[name]
		if !ok {
			return nil, errors.New("backup missing expected entry")
		}
		sum := sha256.Sum256(data)
		if hex.EncodeToString(sum[:]) != expected {
			return nil, errors.New("backup checksum verification failed")
		}
	}

	var boardResult *cloudarchive.Result
	if boardData, ok := files["board.fenarchive"]; ok {
		if _, err := cloudarchive.Inspect(bytes.NewReader(boardData)); err != nil {
			return nil, fmt.Errorf("invalid embedded board archive: %w", err)
		}
		res, err := cloudarchive.ImportWithOptions(context.Background(), service.Scope.Home, cloudarchive.ImportOptions{
			BoardRoot: filepath.Join(service.Scope.Storage, "board"),
		}, bytes.NewReader(boardData))
		if err != nil {
			return nil, fmt.Errorf("restore board archive: %w", err)
		}
		boardResult = &res
	}

	var sessions []Session
	if raw, ok := files["sessions.json"]; ok {
		if err := json.Unmarshal(raw, &sessions); err != nil {
			return nil, errors.New("invalid sessions metadata in backup")
		}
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
		if logData, ok := files["trajectories/"+session.ID+".log"]; ok {
			sessionDir := server.Store.SessionPath(workspace.ID, session.ID)
			if err := os.MkdirAll(sessionDir, 0700); err != nil {
				return nil, err
			}
			logPath := filepath.Join(sessionDir, "trajectory.log")
			if err := os.WriteFile(logPath, logData, 0600); err != nil {
				return nil, err
			}
		}
		restoredSessions++
	}
	return map[string]any{
		"backup_id":         manifest.ID,
		"board":             boardResult,
		"sessions_restored": restoredSessions,
		"sessions_existing": skippedSessions,
	}, nil
}
