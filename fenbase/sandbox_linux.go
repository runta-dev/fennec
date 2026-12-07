package fenbase

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

type sandboxProfile struct {
	Root            string
	Command         []string
	Directory       string
	ReadOnly        []string
	Writable        []string
	Environment     []string
	NetworkAllow    []string
	ProxyExecutable string
	Sidecar         []string
	SidecarReady    string
}
type notification struct {
	ID    uint64
	PID   uint32
	Flags uint32
	Data  struct {
		Number int32
		Arch   uint32
		IP     uint64
		Args   [6]uint64
	}
}
type notificationResponse struct {
	ID    uint64
	Value int64
	Error int32
	Flags uint32
}

func landlock(profile sandboxProfile) error {
	abi, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, 0, 0, 1)
	if errno == unix.ENOSYS || errno == unix.EOPNOTSUPP || (errno == 0 && abi < 3) {
		return nil
	}
	if errno != 0 {
		return fmt.Errorf("Landlock required: %w", errno)
	}
	if abi < 3 {
		return errors.New("Landlock ABI >=3 required")
	}
	const readRights = uint64((1 << 2) | (1 << 3))
	const allRights = uint64((1 << 15) - 1)
	ruleset := struct{ Handled uint64 }{allRights}
	fd, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, uintptr(unsafe.Pointer(&ruleset)), unsafe.Sizeof(ruleset), 0)
	if errno != 0 {
		return errno
	}
	defer unix.Close(int(fd))
	add := func(name string, rights uint64) error {
		pathFD, err := unix.Open(name, unix.O_PATH|unix.O_CLOEXEC, 0)
		if err != nil {
			return err
		}
		defer unix.Close(pathFD)
		info, err := os.Stat(name)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			rights &= uint64((1 << 0) | (1 << 1) | (1 << 2) | (1 << 14))
		}
		rule := struct {
			Allowed uint64
			Parent  int32
			Padding uint32
		}{rights, int32(pathFD), 0}
		_, _, errno := unix.Syscall6(unix.SYS_LANDLOCK_ADD_RULE, fd, 1, uintptr(unsafe.Pointer(&rule)), 0, 0, 0)
		if errno != 0 {
			return errno
		}
		return nil
	}
	for _, name := range profile.ReadOnly {
		if err := add(name, readRights); err != nil {
			return err
		}
	}
	for _, name := range profile.Writable {
		if err := add(name, allRights&^1); err != nil {
			return err
		}
	}
	if err := add(profile.Command[0], 1|readRights); err != nil {
		return err
	}
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return err
	}
	_, _, errno = unix.Syscall(unix.SYS_LANDLOCK_RESTRICT_SELF, fd, 0, 0)
	if errno != 0 {
		return errno
	}
	return nil
}

func mountSandbox(profile sandboxProfile) error {
	if err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""); err != nil {
		return err
	}
	if err := unix.Mount("tmpfs", profile.Root, "tmpfs", unix.MS_NOSUID|unix.MS_NODEV, "mode=0700,size=16m"); err != nil {
		return err
	}
	for _, directory := range []string{"tmp", "proc", "etc"} {
		if err := os.MkdirAll(filepath.Join(profile.Root, directory), 0700); err != nil {
			return err
		}
	}
	if err := unix.Mount("tmpfs", filepath.Join(profile.Root, "tmp"), "tmpfs", unix.MS_NOSUID|unix.MS_NODEV|unix.MS_NOEXEC, "mode=1777,size=64m"); err != nil {
		return err
	}
	if err := unix.Mount("proc", filepath.Join(profile.Root, "proc"), "proc", unix.MS_NOSUID|unix.MS_NODEV|unix.MS_NOEXEC|unix.MS_RDONLY, ""); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(profile.Root, "etc", "hosts"), []byte(networkHosts(profile.NetworkAllow)), 0644); err != nil {
		return err
	}
	type binding struct {
		source   string
		writable bool
	}
	bindings := []binding{}
	seen := map[string]bool{}
	for _, source := range append(append([]string{}, profile.ReadOnly...), profile.Command[0]) {
		if !seen[source] {
			bindings = append(bindings, binding{source, false})
			seen[source] = true
		}
	}
	for _, source := range profile.Writable {
		bindings = append(bindings, binding{source, true})
	}
	for _, item := range bindings {
		if !filepath.IsAbs(item.source) || filepath.Clean(item.source) != item.source || item.source == "/" {
			return errors.New("invalid sandbox mount")
		}
		info, err := os.Stat(item.source)
		if err != nil {
			return err
		}
		target := filepath.Join(profile.Root, item.source)
		if info.IsDir() {
			err = os.MkdirAll(target, 0700)
		} else {
			err = os.MkdirAll(filepath.Dir(target), 0700)
			if err == nil {
				var file *os.File
				file, err = os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
				if err == nil {
					file.Close()
				}
			}
		}
		if err != nil && !os.IsExist(err) {
			return err
		}
	}
	for _, item := range bindings {
		target := filepath.Join(profile.Root, item.source)
		if err := unix.Mount(item.source, target, "", unix.MS_BIND, ""); err != nil {
			return err
		}
		flags := uintptr(unix.MS_BIND | unix.MS_REMOUNT | unix.MS_NOSUID)
		if !item.writable {
			flags |= unix.MS_RDONLY
		}
		if err := unix.Mount("", target, "", flags, ""); err != nil {
			return err
		}
	}
	if err := unix.Mount("", profile.Root, "tmpfs", unix.MS_REMOUNT|unix.MS_RDONLY|unix.MS_NOSUID|unix.MS_NODEV, ""); err != nil {
		return err
	}
	if err := unix.Chroot(profile.Root); err != nil {
		return err
	}
	if err := os.Chdir(profile.Directory); err != nil {
		return err
	}
	header := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	data := [2]unix.CapUserData{}
	return unix.Capset(&header, &data[0])
}

func executionFilter() (int, error) {
	if runtime.GOARCH != "amd64" {
		return -1, errors.New("strict sandbox currently requires Linux amd64")
	}
	filter := []unix.SockFilter{
		{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 4},
		{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, Jt: 1, K: unix.AUDIT_ARCH_X86_64},
		{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_KILL_PROCESS},
		{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 0},
		{Code: unix.BPF_JMP | unix.BPF_JSET | unix.BPF_K, Jf: 1, K: 0x40000000},
		{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_KILL_PROCESS},
	}
	for _, number := range []uint32{59, 322} {
		filter = append(filter, unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, Jf: 1, K: number}, unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_USER_NOTIF})
	}
	filter = append(filter, unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, Jf: 1, K: 435}, unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ERRNO | uint32(unix.ENOSYS)})
	filter = append(filter, unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, Jf: 4, K: 56}, unix.SockFilter{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 16}, unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JSET | unix.BPF_K, Jt: 1, K: unix.CLONE_THREAD}, unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ERRNO | uint32(unix.EPERM)}, unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ALLOW})
	for _, number := range []uint32{57, 58, 62, 101, 155, 161, 165, 166, 169, 175, 176, 200, 246, 248, 249, 250, 272, 298, 303, 304, 308, 310, 311, 313, 321, 323, 424, 425, 426, 427, 434} {
		filter = append(filter, unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, Jf: 1, K: number}, unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ERRNO | uint32(unix.EPERM)})
	}
	filter = append(filter, unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ALLOW})
	program := unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]}
	fd, _, errno := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, unix.SECCOMP_FILTER_FLAG_NEW_LISTENER, uintptr(unsafe.Pointer(&program)))
	if errno != 0 {
		return -1, errno
	}
	return int(fd), nil
}

func SandboxMain() bool {
	if len(os.Args) != 2 || (os.Args[1] != "_sandbox" && os.Args[1] != "_sidecar") {
		return false
	}
	runtime.LockOSThread()
	file := os.NewFile(3, "sandbox-profile")
	var profile sandboxProfile
	err := json.NewDecoder(file).Decode(&profile)
	file.Close()
	if err == nil && os.Args[1] == "_sandbox" {
		err = startNetworkProxy(&profile)
	}
	if err == nil && os.Args[1] == "_sandbox" {
		err = mountSandbox(profile)
	}
	if err == nil {
		err = unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0)
	}
	if err == nil && os.Args[1] == "_sandbox" {
		err = launchNetworkProxy(&profile)
	}
	if err == nil && len(profile.Sidecar) > 0 && os.Args[1] == "_sandbox" {
		err = launchSidecar(profile)
	}
	if err == nil {
		err = landlock(profile)
	}
	if err == nil {
		err = unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0)
	}
	var listener int
	if err == nil {
		listener, err = executionFilter()
	}
	if err == nil {
		err = unix.Sendmsg(4, []byte{1}, unix.UnixRights(listener), nil, 0)
		unix.Close(listener)
	}
	unix.Close(4)
	if err == nil {
		err = syscall.Exec(profile.Command[0], profile.Command, profile.Environment)
	}
	fmt.Fprintln(os.Stderr, "sandbox:", err)
	os.Exit(126)
	return true
}

func sandboxCommand(profile sandboxProfile) (*exec.Cmd, func(), error) {
	if len(profile.Command) == 0 {
		return nil, nil, errors.New("missing harness executable")
	}
	root, err := os.MkdirTemp("", "fenbase-sandbox-")
	if err != nil {
		return nil, nil, err
	}
	profile.Root = root
	executable, err := os.Executable()
	if err != nil {
		return nil, nil, err
	}
	profile.ProxyExecutable = executable
	profile.ReadOnly = append(profile.ReadOnly, executable)
	reader, writer, err := os.Pipe()
	if err != nil {
		return nil, nil, err
	}
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_SEQPACKET|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		reader.Close()
		writer.Close()
		return nil, nil, err
	}
	child := os.NewFile(uintptr(pair[1]), "sandbox-control")
	networkPair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_SEQPACKET|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		reader.Close()
		writer.Close()
		child.Close()
		unix.Close(pair[0])
		os.RemoveAll(root)
		return nil, nil, err
	}
	networkChild := os.NewFile(uintptr(networkPair[1]), "network-control")
	command := exec.Command(executable, "_sandbox")
	command.ExtraFiles = []*os.File{reader, child, networkChild}
	command.Env = []string{"GODEBUG=asyncpreemptoff=1"}
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL, Cloneflags: syscall.CLONE_NEWUSER | syscall.CLONE_NEWPID | syscall.CLONE_NEWIPC | syscall.CLONE_NEWUTS | syscall.CLONE_NEWNS | syscall.CLONE_NEWNET, UidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getuid(), Size: 1}}, GidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getgid(), Size: 1}}, GidMappingsEnableSetgroups: false}
	cleanup := func() {
		reader.Close()
		writer.Close()
		child.Close()
		networkChild.Close()
		unix.Shutdown(networkPair[0], unix.SHUT_RDWR)
		unix.Close(pair[0])
		os.RemoveAll(root)
	}
	go networkBroker(networkPair[0], profile.NetworkAllow)
	go func() { json.NewEncoder(writer).Encode(profile); writer.Close() }()
	go func() {
		for {
			control := make([]byte, 128)
			buffer := make([]byte, 1)
			read, count, _, _, err := unix.Recvmsg(pair[0], buffer, control, 0)
			if err != nil || read == 0 {
				return
			}
			messages, err := unix.ParseSocketControlMessage(control[:count])
			if err != nil {
				return
			}
			for _, message := range messages {
				rights, err := unix.ParseUnixRights(&message)
				if err != nil || len(rights) != 1 {
					continue
				}
				listener := rights[0]
				unix.CloseOnExec(listener)
				go func(listener int) {
					defer unix.Close(listener)
					first := true
					for {
						var request notification
						_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(listener), 0xc0502100, uintptr(unsafe.Pointer(&request)))
						if errno == unix.EINTR {
							continue
						}
						if errno != 0 {
							return
						}
						response := notificationResponse{ID: request.ID, Error: -int32(unix.EPERM)}
						if first {
							response.Error = 0
							response.Flags = 1
							first = false
						}
						unix.Syscall(unix.SYS_IOCTL, uintptr(listener), 0xc0182101, uintptr(unsafe.Pointer(&response)))
					}
				}(listener)
			}
		}
	}()
	return command, cleanup, nil
}

func launchSidecar(profile sandboxProfile) error {
	reader, writer, err := os.Pipe()
	if err != nil {
		return err
	}
	defer reader.Close()
	defer writer.Close()
	control := os.NewFile(4, "execution-monitor")
	command := exec.Command(profile.ProxyExecutable, "_sidecar")
	command.ExtraFiles = []*os.File{reader, control}
	command.Env = []string{"GODEBUG=asyncpreemptoff=1"}
	command.Stderr = os.Stderr
	profile.Command = profile.Sidecar
	profile.Sidecar = nil
	if err = command.Start(); err != nil {
		return err
	}
	if err = json.NewEncoder(writer).Encode(profile); err != nil {
		return err
	}
	writer.Close()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		connection, err := net.DialTimeout("tcp", profile.SidecarReady, 100*time.Millisecond)
		if err == nil {
			connection.Close()
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return errors.New("trusted service did not become ready")
}
