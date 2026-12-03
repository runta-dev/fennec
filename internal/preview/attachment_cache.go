package preview

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

var attachmentCacheMu sync.Mutex
var attachmentDigest = regexp.MustCompile(`^[a-f0-9]{64}$`)
var attachmentExtension = regexp.MustCompile(`^\.[a-z0-9]{1,12}$`)

func CachedAttachment(root, id, name string, size int64, fetch func() ([]byte, error)) (string, error) {
	if !filepath.IsAbs(root) || !attachmentDigest.MatchString(id) || size <= 0 || size > MaxBytes {
		return "", ErrInvalid
	}
	attachmentCacheMu.Lock()
	defer attachmentCacheMu.Unlock()
	ext := strings.ToLower(filepath.Ext(name))
	if !attachmentExtension.MatchString(ext) {
		ext = ".bin"
	}
	path := filepath.Join(root, id+ext)
	if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() && info.Size() == size {
		if data, err := os.ReadFile(path); err == nil {
			digest := sha256.Sum256(data)
			if hex.EncodeToString(digest[:]) == id {
				now := time.Now()
				_ = os.Chtimes(path, now, now)
				return path, nil
			}
		}
	}
	data, err := fetch()
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(data)
	if int64(len(data)) != size || hex.EncodeToString(digest[:]) != id {
		return "", errors.New("attachment content verification failed")
	}
	if err = os.MkdirAll(root, 0700); err != nil {
		return "", err
	}
	file, err := os.CreateTemp(root, ".download-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if _, err = file.Write(data); err != nil {
		return "", err
	}
	if err = file.Close(); err != nil {
		return "", err
	}
	if err = os.Rename(file.Name(), path); err != nil {
		return "", err
	}
	pruneAttachments(root, path, 512<<20)
	return path, nil
}

func pruneAttachments(root, keep string, limit int64) {
	entries, _ := os.ReadDir(root)
	var files []os.FileInfo
	var total int64
	for _, entry := range entries {
		if !attachmentDigest.MatchString(strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name()))) {
			continue
		}
		if info, err := entry.Info(); err == nil && info.Mode().IsRegular() {
			files = append(files, info)
			total += info.Size()
		}
	}
	sort.Slice(files, func(left, right int) bool { return files[left].ModTime().Before(files[right].ModTime()) })
	for _, file := range files {
		path := filepath.Join(root, file.Name())
		if total <= limit {
			break
		}
		if path != keep && os.Remove(path) == nil {
			total -= file.Size()
		}
	}
}
