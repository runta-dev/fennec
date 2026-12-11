//go:build linux

package launcher

import (
	"bytes"
	"fmt"
	"os"
	"strings"
)

func parentProcessInfo(ppid int) (comm string, cmdline []string, ok bool) {
	commBytes, err := os.ReadFile(fmt.Sprintf("/proc/%d/comm", ppid))
	if err != nil {
		return "", nil, false
	}
	comm = strings.TrimSpace(string(commBytes))
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", ppid))
	if err == nil && len(raw) > 0 {
		parts := bytes.Split(bytes.TrimRight(raw, "\x00"), []byte{0})
		cmdline = make([]string, 0, len(parts))
		for _, part := range parts {
			cmdline = append(cmdline, string(part))
		}
	}
	return comm, cmdline, comm != ""
}
