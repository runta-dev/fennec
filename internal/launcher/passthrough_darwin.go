//go:build darwin

package launcher

import (
	"bytes"

	"golang.org/x/sys/unix"
)

func parentProcessInfo(ppid int) (comm string, cmdline []string, ok bool) {
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", ppid)
	if err != nil || kp == nil {
		return "", nil, false
	}
	rawComm := kp.Proc.P_comm[:]
	if end := bytes.IndexByte(rawComm, 0); end >= 0 {
		rawComm = rawComm[:end]
	}
	comm = string(rawComm)
	if rawArgs, err := unix.SysctlRaw("kern.procargs2", ppid); err == nil {
		if parsed, parsedOK := parseProcArgs2(rawArgs); parsedOK {
			cmdline = parsed
		}
	}
	return comm, cmdline, comm != ""
}
