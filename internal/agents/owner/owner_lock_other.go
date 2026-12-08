//go:build !linux

package owner

import "sync"

var projectOwnerLocks = struct {
	mu   sync.Mutex
	held map[string]bool
}{held: map[string]bool{}}

// lockProjectOwner serializes owner runs per project within the process on
// platforms without Linux flock semantics (FEN-1238).
func lockProjectOwner(mainDir string) (release func(), locked bool, err error) {
	if mainDir == "" {
		return func() {}, true, nil
	}
	projectOwnerLocks.mu.Lock()
	if projectOwnerLocks.held[mainDir] {
		projectOwnerLocks.mu.Unlock()
		return nil, false, nil
	}
	projectOwnerLocks.held[mainDir] = true
	projectOwnerLocks.mu.Unlock()
	return func() {
		projectOwnerLocks.mu.Lock()
		delete(projectOwnerLocks.held, mainDir)
		projectOwnerLocks.mu.Unlock()
	}, true, nil
}
