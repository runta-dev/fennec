package agentcmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

type EntryRecord struct {
	Link           string `json:"link"`
	Target         string `json:"target"`
	Wrapper        string `json:"wrapper"`
	PendingWrapper string `json:"pending_wrapper,omitempty"`
	Moved          bool   `json:"moved,omitempty"`
}

var ErrManagedLauncher = errors.New("managed launcher is not an original agent executable")

func OriginalEntry(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	header := make([]byte, 128)
	count, _ := file.Read(header)
	file.Close()
	if bytes.Contains(header[:count], []byte("# Fennec managed launcher v1\n")) {
		return "", ErrManagedLauncher
	}
	if !bytes.Contains(header[:count], []byte("# Fennec managed entry v1\n")) {
		return path, nil
	}
	data, err := os.ReadFile(path + ".fennec-original.json")
	if err != nil {
		return "", fmt.Errorf("managed entry backup unavailable")
	}
	var record EntryRecord
	if len(data) > 65536 || json.Unmarshal(data, &record) != nil || !filepath.IsAbs(record.Target) {
		return "", fmt.Errorf("invalid managed entry backup")
	}
	current, err := os.ReadFile(path)
	if err != nil || (!bytes.Equal(current, []byte(record.Wrapper)) && (record.PendingWrapper == "" || !bytes.Equal(current, []byte(record.PendingWrapper)))) {
		return "", fmt.Errorf("managed entry changed")
	}
	target, err := filepath.EvalSymlinks(record.Target)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(target)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&0111 == 0 {
		return "", fmt.Errorf("original executable unavailable")
	}
	if same, err := os.Stat(path); err == nil && os.SameFile(same, info) {
		return "", fmt.Errorf("recursive entry")
	}
	targetFile, err := os.Open(target)
	if err != nil {
		return "", err
	}
	count, _ = targetFile.Read(header)
	targetFile.Close()
	if bytes.Contains(header[:count], []byte("# Fennec managed")) {
		return "", fmt.Errorf("nested managed entry")
	}
	return target, nil
}
