package byoc

import (
	"encoding/json"
	"slices"
	"testing"
)

type seccompRule struct {
	Names    []string `json:"names"`
	Action   string   `json:"action"`
	ErrnoRet *int     `json:"errnoRet"`
	Includes struct {
		Caps []string `json:"caps"`
	} `json:"includes"`
	Excludes struct {
		Caps []string `json:"caps"`
	} `json:"excludes"`
}

// browserSeccompAction is what the embedded profile answers a container
// started by `fen cloud byoc deploy`, which has no CAP_SYS_ADMIN: the action
// and, for SCMP_ACT_ERRNO, the errno (1, EPERM, when the profile sets none).
func browserSeccompAction(t *testing.T, name string) (string, int) {
	t.Helper()
	var profile struct {
		DefaultAction string        `json:"defaultAction"`
		Syscalls      []seccompRule `json:"syscalls"`
	}
	if err := json.Unmarshal([]byte(browserSeccomp), &profile); err != nil {
		t.Fatal(err)
	}
	for _, rule := range profile.Syscalls {
		if !slices.Contains(rule.Names, name) || slices.Contains(rule.Includes.Caps, "CAP_SYS_ADMIN") {
			continue
		}
		errno := 1
		if rule.ErrnoRet != nil {
			errno = *rule.ErrnoRet
		}
		return rule.Action, errno
	}
	return profile.DefaultAction, 1
}

// runc 1.2.8 / 1.3.3 and later refuse to start a container when openat2 is
// unavailable ("unsafe procfs detected"), and glibc creates threads with
// clone3 and falls back to clone only on ENOSYS. Both must hold for the
// self-hosted computer to start and run on current Linux distributions.
func TestBrowserSeccompStartsOnCurrentRuntimes(t *testing.T) {
	for _, name := range []string{"openat2", "close_range", "pidfd_open", "faccessat2", "epoll_pwait2", "clone", "unshare", "setns"} {
		if action, _ := browserSeccompAction(t, name); action != "SCMP_ACT_ALLOW" {
			t.Errorf("%s: %s, want SCMP_ACT_ALLOW", name, action)
		}
	}
	if action, errno := browserSeccompAction(t, "clone3"); action != "SCMP_ACT_ERRNO" || errno != 38 {
		t.Errorf("clone3: %s errno %d, want SCMP_ACT_ERRNO with ENOSYS (38)", action, errno)
	}
	// As in Docker's default profile, the new mount API stays refused without
	// CAP_SYS_ADMIN.
	for _, name := range []string{"fsopen", "fsconfig", "fsmount", "open_tree", "move_mount", "mount_setattr"} {
		if action, _ := browserSeccompAction(t, name); action == "SCMP_ACT_ALLOW" {
			t.Errorf("%s is allowed without CAP_SYS_ADMIN", name)
		}
	}
}
