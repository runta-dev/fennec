package computer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fennec/internal/filewatch"
	"fennec/internal/terminalstream"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

type serviceVersionInfo struct {
	Version       string `json:"version"`
	SHA256        string `json:"sha256,omitempty"`
	PID           int    `json:"pid"`
	ActiveScreens int    `json:"active_screens"`
}

type upgradePlan struct {
	Binary string
	From   terminalstream.BuildInfo
	To     terminalstream.BuildInfo
	Reason string
}

type installedBinary struct {
	Path  string
	Build terminalstream.BuildInfo
}

type binaryCacheEntry struct {
	path    string
	modTime time.Time
	size    int64
	result  installedBinary
	valid   bool
}

var (
	installedCacheMu sync.Mutex
	installedCache   = make(map[string]*binaryCacheEntry)
)

func serviceLogPath(home string) string {
	return filepath.Join(home, ".fen", "computer", "service.log")
}

func installedTerminalLink(home string) string {
	return filepath.Join(home, ".local", "fennec", "bin", "fennec-terminal")
}

func openServiceLog(home string) (*os.File, error) {
	path := serviceLogPath(home)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	return os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
}

func formatBuild(info terminalstream.BuildInfo) string {
	version := info.Version
	if version == "" {
		version = "unknown"
	}
	sha := info.SHA256
	if len(sha) > 12 {
		sha = sha[:12]
	}
	if sha == "" {
		return version
	}
	return version + "@" + sha
}

func logUpgrade(home, reason string, from, to terminalstream.BuildInfo) {
	file, err := openServiceLog(home)
	if err != nil {
		return
	}
	defer file.Close()
	fmt.Fprintf(file, "%s computer serve: restarting for binary upgrade (reason=%s, from=%s, to=%s)\n",
		time.Now().UTC().Format(time.RFC3339), reason, formatBuild(from), formatBuild(to))
}

func logServiceLine(home, message string) {
	file, err := openServiceLog(home)
	if err != nil {
		return
	}
	defer file.Close()
	fmt.Fprintf(file, "%s computer serve: %s\n", time.Now().UTC().Format(time.RFC3339), message)
}

func fileSHA256(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func probeBinaryVersion(ctx context.Context, binary string) string {
	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(probeCtx, binary, "version").Output()
	if err != nil {
		return ""
	}
	var info terminalstream.BuildInfo
	if json.Unmarshal(out, &info) != nil {
		return ""
	}
	return info.Version
}

func resolveInstalledBinaryCached(ctx context.Context, linkPath string, runningSHA string) (installedBinary, bool) {
	resolved, err := filepath.EvalSymlinks(linkPath)
	if err != nil {
		return installedBinary{}, false
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
		return installedBinary{}, false
	}

	installedCacheMu.Lock()
	entry := installedCache[linkPath]
	if entry != nil && entry.valid && entry.path == resolved && entry.modTime.Equal(info.ModTime()) && entry.size == info.Size() {
		cached := entry.result
		installedCacheMu.Unlock()
		if cached.Build.SHA256 != runningSHA && cached.Build.Version == "" {
			if version := probeBinaryVersion(ctx, resolved); version != "" {
				cached.Build.Version = version
				installedCacheMu.Lock()
				if cur := installedCache[linkPath]; cur == entry && cur.path == resolved {
					cur.result.Build.Version = version
				}
				installedCacheMu.Unlock()
			}
		}
		return cached, true
	}
	installedCacheMu.Unlock()

	sha, err := fileSHA256(resolved)
	if err != nil || sha == "" {
		return installedBinary{}, false
	}
	result := installedBinary{
		Path:  resolved,
		Build: terminalstream.BuildInfo{SHA256: sha},
	}
	if sha != runningSHA {
		result.Build.Version = probeBinaryVersion(ctx, resolved)
	}

	installedCacheMu.Lock()
	installedCache[linkPath] = &binaryCacheEntry{
		path:    resolved,
		modTime: info.ModTime(),
		size:    info.Size(),
		result:  result,
		valid:   true,
	}
	installedCacheMu.Unlock()
	return result, true
}

func preferredServiceBinary(home string) (string, error) {
	if target, ok := resolveInstalledBinaryCached(context.Background(), installedTerminalLink(home), ""); ok {
		return target.Path, nil
	}
	return os.Executable()
}

func startDetachedService(home, binary string) error {
	command := exec.Command(binary, "computer", "serve")
	command.Env = append(os.Environ(), "HOME="+home)
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if logFile, err := openServiceLog(home); err == nil {
		command.Stdout = logFile
		command.Stderr = logFile
		defer logFile.Close()
	}
	if err := command.Start(); err != nil {
		return err
	}
	go command.Wait()
	return nil
}

func (service *Service) installedLink() string {
	if service.binaryLink != "" {
		return service.binaryLink
	}
	return installedTerminalLink(service.Home)
}

func (service *Service) notifyScreenEnded() {
	if service.screenEnded == nil {
		return
	}
	select {
	case service.screenEnded <- struct{}{}:
	default:
	}
}

func (service *Service) activeScreenCountLocked() int {
	count := service.activeStreams
	for _, record := range service.records {
		if record.State == "active" {
			count++
		}
	}
	return count
}

func (service *Service) tryStartUpgrade(target installedBinary, reason string) bool {
	service.mu.Lock()
	if service.upgrading || service.activeScreenCountLocked() > 0 {
		service.mu.Unlock()
		return false
	}
	service.upgrading = true
	service.upgrade = &upgradePlan{
		Binary: target.Path,
		From:   service.runningBuild,
		To:     target.Build,
		Reason: reason,
	}
	onUpgrade := service.onUpgrade
	service.mu.Unlock()
	if onUpgrade != nil {
		onUpgrade()
	}
	return true
}

func (service *Service) handleVersion(writer http.ResponseWriter, _ *http.Request) {
	service.mu.Lock()
	active := service.activeScreenCountLocked()
	build := service.runningBuild
	service.mu.Unlock()
	writer.Header().Set("Content-Type", "application/json")
	json.NewEncoder(writer).Encode(serviceVersionInfo{
		Version:       build.Version,
		SHA256:        build.SHA256,
		PID:           os.Getpid(),
		ActiveScreens: active,
	})
}

func (service *Service) handleUpgrade(writer http.ResponseWriter, request *http.Request) {
	if service.runningBuild.SHA256 == "" {
		writer.Header().Set("Content-Type", "application/json")
		json.NewEncoder(writer).Encode(map[string]bool{"upgrading": false})
		return
	}
	target, ok := resolveInstalledBinaryCached(request.Context(), service.installedLink(), service.runningBuild.SHA256)
	if !ok || target.Build.SHA256 == service.runningBuild.SHA256 {
		writer.Header().Set("Content-Type", "application/json")
		json.NewEncoder(writer).Encode(map[string]bool{"upgrading": false})
		return
	}
	if !service.tryStartUpgrade(target, "stale service replaced on dial while idle") {
		http.Error(writer, "active screens in progress", http.StatusConflict)
		return
	}
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(http.StatusAccepted)
	json.NewEncoder(writer).Encode(map[string]bool{"upgrading": true})
}

func (service *Service) watchUpgrade(ctx context.Context, pollInterval, deferredInterval time.Duration) {
	if service.runningBuild.SHA256 == "" {
		return
	}
	if pollInterval <= 0 {
		pollInterval = 30 * time.Second
	}
	if deferredInterval <= 0 {
		deferredInterval = 2 * time.Second
	}
	linkPath := service.installedLink()
	changes := filewatch.Watch(ctx, []string{linkPath}, pollInterval)
	deferred := false

	check := func() bool {
		target, ok := resolveInstalledBinaryCached(ctx, linkPath, service.runningBuild.SHA256)
		if !ok || target.Build.SHA256 == service.runningBuild.SHA256 {
			deferred = false
			return false
		}
		reason := "binary changed while idle"
		if deferred {
			reason = "binary changed, deferred until active screens ended"
		}
		if service.tryStartUpgrade(target, reason) {
			return true
		}
		deferred = true
		return false
	}

	if check() {
		return
	}
	for {
		var deferredTimer *time.Timer
		var deferredCh <-chan time.Time
		if deferred {
			deferredTimer = time.NewTimer(deferredInterval)
			deferredCh = deferredTimer.C
		}
		select {
		case <-ctx.Done():
			if deferredTimer != nil {
				deferredTimer.Stop()
			}
			return
		case <-changes:
		case <-service.screenEnded:
		case <-deferredCh:
		}
		if deferredTimer != nil {
			deferredTimer.Stop()
		}
		if check() {
			return
		}
	}
}

func peerPID(conn net.Conn) int {
	unixConn, ok := conn.(*net.UnixConn)
	if !ok {
		return 0
	}
	raw, err := unixConn.SyscallConn()
	if err != nil {
		return 0
	}
	pid := 0
	err = raw.Control(func(fd uintptr) {
		cred, err := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
		if err == nil && cred.Uid == uint32(os.Getuid()) && cred.Pid > 0 {
			pid = int(cred.Pid)
		}
	})
	if err != nil {
		return 0
	}
	return pid
}

func queryServiceVersion(ctx context.Context, home string) (info serviceVersionInfo, status int, pid int, err error) {
	path := serviceSocket(home)
	dialCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(dialCtx, "unix", path)
	if err != nil {
		return serviceVersionInfo{}, 0, 0, err
	}
	pid = peerPID(conn)
	used := false
	transport := &http.Transport{
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			if used {
				return nil, errors.New("connection already used")
			}
			used = true
			return conn, nil
		},
		DisableKeepAlives: true,
	}
	defer func() {
		transport.CloseIdleConnections()
		if !used {
			conn.Close()
		}
	}()
	client := &http.Client{Transport: transport, Timeout: 2 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://computer.fennec/version", nil)
	if err != nil {
		return serviceVersionInfo{}, 0, pid, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return serviceVersionInfo{}, 0, pid, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		if decErr := json.NewDecoder(resp.Body).Decode(&info); decErr != nil {
			return serviceVersionInfo{}, resp.StatusCode, pid, decErr
		}
	}
	return info, resp.StatusCode, pid, nil
}

func requestServiceUpgrade(ctx context.Context, home string) (int, error) {
	path := serviceSocket(home)
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", path)
		},
		DisableKeepAlives: true,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 3 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://computer.fennec/upgrade", nil)
	if err != nil {
		return 0, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	return resp.StatusCode, nil
}

func waitForProcessExit(ctx context.Context, pid int, timeout time.Duration) bool {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		err := syscall.Kill(pid, 0)
		if errors.Is(err, syscall.ESRCH) {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-deadline.C:
			return false
		case <-ticker.C:
		}
	}
}

func waitForServiceSocket(ctx context.Context, home string, timeout time.Duration) bool {
	path := serviceSocket(home)
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		if conn, err := (&net.Dialer{}).DialContext(ctx, "unix", path); err == nil {
			conn.Close()
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-deadline.C:
			return false
		case <-ticker.C:
		}
	}
}

func waitForUpgradedService(ctx context.Context, home string, oldPID int, wantSHA string, timeout time.Duration) {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		if info, status, _, err := queryServiceVersion(ctx, home); err == nil && status == http.StatusOK {
			if info.SHA256 == wantSHA || (oldPID > 0 && info.PID != oldPID) {
				return
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-deadline.C:
			return
		case <-ticker.C:
		}
	}
}

// EnsureFreshService checks whether an already-running computer serve uses an
// outdated terminal binary and replaces it when no browser screens are active.
// If computer serve is not running, EnsureFreshService does not start it.
func EnsureFreshService(ctx context.Context, home string) {
	target, ok := resolveInstalledBinaryCached(ctx, installedTerminalLink(home), "")
	if !ok || target.Build.SHA256 == "" {
		return
	}
	info, status, _, err := queryServiceVersion(ctx, home)
	if err != nil {
		return
	}
	if status == http.StatusOK {
		if info.SHA256 == "" || info.SHA256 == target.Build.SHA256 || info.ActiveScreens > 0 {
			return
		}
		code, err := requestServiceUpgrade(ctx, home)
		if err == nil && code == http.StatusAccepted {
			waitForUpgradedService(ctx, home, info.PID, target.Build.SHA256, 15*time.Second)
		}
		return
	}
	if status != http.StatusNotFound {
		return
	}
	// An older service cannot tell us whether it is in use. Let it
	// finish naturally instead of terminating a live browser.
}

func EnsureSharedBrowser(ctx context.Context, home string) {
	profileDir, err := DefaultProfileDir()
	if err != nil || !hasPersistedProfile(profileDir) {
		return
	}
	ensureCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if _, err := QueryCDP(ensureCtx, home); err != nil {
		logServiceLine(home, fmt.Sprintf("ensure shared browser failed: %v", err))
	}
}
