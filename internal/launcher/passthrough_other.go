//go:build !linux && !darwin

package launcher

func parentProcessInfo(ppid int) (comm string, cmdline []string, ok bool) {
	return "", nil, false
}
