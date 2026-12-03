package installation

import (
	"strings"
	"sync"
	"testing"

	"golang.org/x/sys/unix"
)

// memoryXattrs fakes macOS xattr names on hosts that cannot store them.
type memoryXattrs struct {
	mu   sync.Mutex
	data map[string]map[string][]byte
}

func installMemoryXattrs(t *testing.T) *memoryXattrs {
	t.Helper()
	fake := &memoryXattrs{data: map[string]map[string][]byte{}}
	prevList, prevGet := listXattr, getXattr
	listXattr = fake.list
	getXattr = fake.get
	t.Cleanup(func() {
		listXattr, getXattr = prevList, prevGet
	})
	return fake
}

func (m *memoryXattrs) set(path, name string, value []byte) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.data[path] == nil {
		m.data[path] = map[string][]byte{}
	}
	m.data[path][name] = append([]byte(nil), value...)
}

func (m *memoryXattrs) list(path string, dest []byte) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	attrs := m.data[path]
	if len(attrs) == 0 {
		return 0, nil
	}
	var names []string
	for name := range attrs {
		names = append(names, name)
	}
	// Stable enough for digest: attributeDigest sorts names itself.
	payload := []byte(strings.Join(names, "\x00") + "\x00")
	if dest == nil {
		return len(payload), nil
	}
	if len(dest) < len(payload) {
		return len(payload), unix.ERANGE
	}
	copy(dest, payload)
	return len(payload), nil
}

func (m *memoryXattrs) get(path, name string, dest []byte) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	value, ok := m.data[path][name]
	if !ok {
		return 0, unix.ENODATA
	}
	if dest == nil {
		return len(value), nil
	}
	if len(dest) < len(value) {
		return len(value), unix.ERANGE
	}
	copy(dest, value)
	return len(value), nil
}
