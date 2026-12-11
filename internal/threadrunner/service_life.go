package threadrunner

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"fennec/internal/telemetry"
)

// FEN-1254: why the thread service starts and stops. FEN-1253 saw an
// external cloud computer's service canceled and started again 13 times in
// 80 minutes with nothing saying who stopped it. Two small files in the
// service directory answer that:
//
//   - restart.json is written by Fennec's own install/repair code just
//     before it runs systemctl restart/start or starts the process itself:
//     which caller and why. The stopping service and the next one read it;
//     the next start removes it.
//   - life.json is the running service's own record: when it started, on
//     which boot, the OOM-kill counters then, and whether it stopped in
//     order. A next start that finds it not stopped knows the previous run
//     was killed (SIGKILL, OOM, crash) or the computer rebooted.
//
// Only fixed words and numbers are sent: never a path, unit text or log.

// restartFresh is how long a restart marker explains a stop or a start.
// systemctl restart stops and starts within seconds; a marker older than
// this belongs to an earlier restart.
const restartFresh = 2 * time.Minute

type restartMarker struct {
	Caller string `json:"caller"`
	Reason string `json:"reason"`
	AtMS   int64  `json:"at_ms"`
}

// markRestart records that Fennec itself is about to (re)start the service.
func markRestart(home, caller, reason string) {
	dir := serviceDirectory(home)
	_ = os.MkdirAll(dir, 0o700)
	raw, _ := json.Marshal(restartMarker{Caller: caller, Reason: reason, AtMS: time.Now().UnixMilli()})
	tmp := filepath.Join(dir, ".restart.json.tmp")
	if os.WriteFile(tmp, raw, 0o600) == nil {
		_ = os.Rename(tmp, filepath.Join(dir, "restart.json"))
	}
}

// freshRestart is the marker Fennec wrote within restartFresh, if any.
func freshRestart(home string, now time.Time) (restartMarker, bool) {
	var marker restartMarker
	raw, err := os.ReadFile(filepath.Join(serviceDirectory(home), "restart.json"))
	if err != nil || json.Unmarshal(raw, &marker) != nil {
		return restartMarker{}, false
	}
	at := time.UnixMilli(marker.AtMS)
	if marker.AtMS <= 0 || now.Sub(at) > restartFresh || at.After(now.Add(time.Minute)) {
		return restartMarker{}, false
	}
	return marker, true
}

type serviceLife struct {
	StartedMS  int64  `json:"started_ms"`
	Boot       string `json:"boot,omitempty"`
	OOMKills   int64  `json:"oom_kills"`
	CgroupOOMs int64  `json:"cgroup_ooms"`
	Stopped    bool   `json:"stopped"`
}

// ServiceRun is one run of "thread-service run".
type ServiceRun struct {
	home    string
	started time.Time
	life    serviceLife
	fields  telemetry.Fields
}

// StartServiceRun records thread_service_started and returns the run, whose
// Stop records thread_service_stopped. Call it after telemetry is configured.
func StartServiceRun(home string) *ServiceRun {
	now := time.Now()
	run := &ServiceRun{home: home, started: now}
	run.life = serviceLife{StartedMS: now.UnixMilli(), Boot: bootID(), OOMKills: systemOOMKills(), CgroupOOMs: cgroupOOMKills()}
	run.fields = telemetry.Fields{"surface": serviceScope()}
	if digest := binaryDigest(); digest != "" {
		run.fields["run_id"] = digest
	}
	fields := copyFields(run.fields)
	fields["step"], fields["method"] = "external", ""
	if marker, ok := freshRestart(home, now); ok {
		fields["step"], fields["method"] = marker.Reason, marker.Caller
	}
	// One marker explains one start: a crash and systemd's own restart soon
	// after must not be blamed on it.
	_ = os.Remove(filepath.Join(serviceDirectory(home), "restart.json"))
	if fields["method"] == "" {
		delete(fields, "method")
	}
	path := filepath.Join(serviceDirectory(home), "life.json")
	var previous serviceLife
	raw, err := os.ReadFile(path)
	switch {
	case err != nil || json.Unmarshal(raw, &previous) != nil || previous.StartedMS <= 0:
		fields["op"] = "none"
	case previous.Boot != "" && run.life.Boot != "" && previous.Boot != run.life.Boot:
		fields["op"] = "reboot"
	case previous.Stopped:
		fields["op"] = "stopped"
	default:
		fields["op"] = "unclean"
	}
	if previous.StartedMS > 0 && (previous.Boot == "" || previous.Boot == run.life.Boot) {
		fields["duration_ms"] = max(0, now.UnixMilli()-previous.StartedMS)
		addDelta(fields, "attempts", previous.OOMKills, run.life.OOMKills)
		addDelta(fields, "in_flight", previous.CgroupOOMs, run.life.CgroupOOMs)
	}
	run.save()
	telemetry.Record("thread_service_started", fields)
	return run
}

// Stop records why this run is ending: signal is "sigterm", "sigint" or
// "returned" (the run loop ended with no signal).
func (run *ServiceRun) Stop(signal string) {
	now := time.Now()
	fields := copyFields(run.fields)
	fields["op"] = signal
	fields["duration_ms"] = now.Sub(run.started).Milliseconds()
	addDelta(fields, "attempts", run.life.OOMKills, systemOOMKills())
	addDelta(fields, "in_flight", run.life.CgroupOOMs, cgroupOOMKills())
	switch marker, ok := freshRestart(run.home, now); {
	case ok && marker.AtMS >= run.life.StartedMS:
		fields["step"], fields["method"] = marker.Reason, marker.Caller
	case signal == "returned":
		fields["step"] = "none"
	default:
		fields["step"] = stopSource()
	}
	run.life.Stopped = true
	run.save()
	telemetry.Record("thread_service_stopped", fields)
}

func (run *ServiceRun) save() {
	dir := serviceDirectory(run.home)
	_ = os.MkdirAll(dir, 0o700)
	raw, _ := json.Marshal(run.life)
	tmp := filepath.Join(dir, ".life.json.tmp")
	if os.WriteFile(tmp, raw, 0o600) == nil {
		_ = os.Rename(tmp, filepath.Join(dir, "life.json"))
	}
}

func copyFields(fields telemetry.Fields) telemetry.Fields {
	out := telemetry.Fields{}
	for k, v := range fields {
		out[k] = v
	}
	return out
}

func addDelta(fields telemetry.Fields, key string, before, after int64) {
	if before >= 0 && after >= before {
		fields[key] = after - before
	}
}

// serviceScope is how the service is supervised: a system unit (root), a
// user unit (systemd --user, which stops with the user manager unless
// lingering) or a plain process (no systemd).
func serviceScope() string {
	switch {
	case !Systemd():
		return "process"
	case os.Geteuid() == 0:
		return "system"
	}
	return "user"
}

// stopSource tells, for a signal Fennec did not send, who sent it as far as
// systemd shows: the whole system shutting down, systemd stopping the unit
// (systemctl stop/restart by someone else, or the user manager exiting), or
// a signal from outside systemd (kill).
var stopSource = func() string {
	if !Systemd() {
		return "signal"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if out, _ := exec.CommandContext(ctx, "systemctl", "is-system-running").Output(); strings.TrimSpace(string(out)) == "stopping" {
		return "system_shutdown"
	}
	args := []string{"show", "fennec-threads.service", "-p", "ActiveState", "--value"}
	if os.Geteuid() != 0 {
		args = append([]string{"--user"}, args...)
	}
	out, err := exec.CommandContext(ctx, "systemctl", args...).Output()
	if err != nil {
		return "unknown"
	}
	if strings.TrimSpace(string(out)) == "deactivating" {
		return "systemd_stop"
	}
	return "signal"
}

func bootID() string {
	raw, _ := os.ReadFile("/proc/sys/kernel/random/boot_id")
	return strings.TrimSpace(string(raw))
}

// systemOOMKills is the kernel's count of OOM kills since boot, -1 when
// unknown. On a cloud VM this covers every process on the computer.
func systemOOMKills() int64 {
	return counter("/proc/vmstat", "oom_kill")
}

// cgroupOOMKills is the OOM-kill count of the cgroup this computer's
// processes are confined to (the container's cgroup namespace root), -1
// when it has none (a VM's root cgroup has no memory.events).
func cgroupOOMKills() int64 {
	return counter("/sys/fs/cgroup/memory.events", "oom_kill")
}

func counter(path, key string) int64 {
	file, err := os.Open(path)
	if err != nil {
		return -1
	}
	defer file.Close()
	scanner := bufio.NewScanner(io.LimitReader(file, 1<<20))
	for scanner.Scan() {
		name, value, ok := strings.Cut(scanner.Text(), " ")
		if ok && name == key {
			if n, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64); err == nil {
				return n
			}
		}
	}
	return -1
}

var terminalDigestDir = regexp.MustCompile(`^[0-9a-f]{64}$`)

// binaryDigest is the running binary's SHA-256 as a UUID-shaped ID: its
// first 32 hex digits with the UUID version and variant bits set, so it
// passes the receiver's ID check. Installed binaries live in a directory
// named after their full digest; other binaries are hashed.
func binaryDigest() string {
	executable, err := os.Executable()
	if err != nil {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(executable); err == nil {
		executable = resolved
	}
	var sum []byte
	if dir := filepath.Base(filepath.Dir(executable)); terminalDigestDir.MatchString(dir) {
		sum, _ = hex.DecodeString(dir)
	} else if file, err := os.Open(executable); err == nil {
		hash := sha256.New()
		_, err = io.Copy(hash, file)
		file.Close()
		if err == nil {
			sum = hash.Sum(nil)
		}
	}
	return DigestID(sum)
}

// DigestID formats the first 16 bytes of a digest as a version-4 UUID.
func DigestID(sum []byte) string {
	if len(sum) < 16 {
		return ""
	}
	b := bytes.Clone(sum[:16])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
