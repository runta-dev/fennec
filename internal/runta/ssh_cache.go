package runta

import (
	"crypto/sha256"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

type sshCacheKey struct {
	endpoint  string
	tokenHash [32]byte
	runtimeID string
	directory string
}

type cachedSSHEntry struct {
	config        *SSHConnectionConfig
	ownedVerified bool
}

type sshIdentityCache struct {
	mu      sync.Mutex
	entries map[sshCacheKey]cachedSSHEntry
}

var verifiedSSHCache = &sshIdentityCache{
	entries: make(map[sshCacheKey]cachedSSHEntry),
}

func makeSSHCacheKey(endpoint, token, id, directory string) sshCacheKey {
	return sshCacheKey{
		endpoint:  strings.TrimRight(endpoint, "/"),
		tokenHash: sha256.Sum256([]byte(token)),
		runtimeID: id,
		directory: directory,
	}
}

func cloneSSHConfig(cfg *SSHConnectionConfig, noDelay bool) *SSHConnectionConfig {
	if cfg == nil {
		return nil
	}
	copied := *cfg
	copied.NoDelay = noDelay
	if cfg.Config != nil {
		clientCfg := *cfg.Config
		copied.Config = &clientCfg
	}
	return &copied
}

func (cache *sshIdentityCache) get(endpoint, token, id, directory string, requireOwned, noDelay bool) *SSHConnectionConfig {
	if endpoint == "" || id == "" || directory == "" {
		return nil
	}
	key := makeSSHCacheKey(endpoint, token, id, directory)
	cache.mu.Lock()
	entry, ok := cache.entries[key]
	cache.mu.Unlock()
	if !ok || entry.config == nil {
		return nil
	}
	if requireOwned && !entry.ownedVerified {
		return nil
	}
	// Ensure the local key and host pin files are still present and unchanged.
	if _, err := os.Stat(filepath.Join(directory, "runtime_key")); err != nil {
		return nil
	}
	if _, err := os.Stat(filepath.Join(directory, "known_hosts")); err != nil {
		return nil
	}
	if disk := cachedSSHConfig(endpoint, id, directory); disk != nil && !sameSSHIdentity(entry.config, disk) {
		return nil
	}
	return cloneSSHConfig(entry.config, noDelay)
}

func (cache *sshIdentityCache) put(endpoint, token, id, directory string, cfg *SSHConnectionConfig, ownedVerified bool) {
	if endpoint == "" || id == "" || directory == "" || cfg == nil {
		return
	}
	key := makeSSHCacheKey(endpoint, token, id, directory)
	stored := cloneSSHConfig(cfg, cfg.NoDelay)
	cache.mu.Lock()
	if existing, ok := cache.entries[key]; ok && existing.ownedVerified && sameSSHIdentity(existing.config, stored) {
		ownedVerified = true
	}
	cache.entries[key] = cachedSSHEntry{
		config:        stored,
		ownedVerified: ownedVerified,
	}
	cache.mu.Unlock()
}

func (cache *sshIdentityCache) invalidate(endpoint, token, id, directory string) {
	key := makeSSHCacheKey(endpoint, token, id, directory)
	cache.mu.Lock()
	delete(cache.entries, key)
	cache.mu.Unlock()
}

// InvalidateSSHCache clears cached SSH keys, host key, and ownership identity
// for id so the next connection attempt re-fetches them from the Runta API.
func (c *Client) InvalidateSSHCache(id, directory string) {
	verifiedSSHCache.invalidate(c.Endpoint, c.Token, id, directory)
}

// IsSSHAuthError reports whether err indicates an SSH authentication or
// host-key verification failure, meaning cached keys or host pins must be
// refreshed from the Runta API.
func IsSSHAuthError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, marker := range []string{
		"unable to authenticate",
		"no supported methods remain",
		"permission denied",
		"host key mismatch",
		"host key verification failed",
		"remote host identification has changed",
	} {
		if strings.Contains(msg, marker) {
			return true
		}
	}
	return false
}
