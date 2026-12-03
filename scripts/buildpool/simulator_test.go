package buildpool

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSimulatorCleanupOnlyStopsOwnedBoot(t *testing.T) {
	for _, alreadyBooted := range []bool{false, true} {
		t.Run(map[bool]string{false: "owned", true: "already-booted"}[alreadyBooted], func(t *testing.T) {
			directory := t.TempDir()
			mock := "#!/bin/sh\necho \"$*\" >> \"$SIM_LOG\"\n"
			if alreadyBooted {
				mock += "if [ \"$2\" = boot ]; then exit 149; fi\n"
			}
			if err := os.WriteFile(filepath.Join(directory, "xcrun"), []byte(mock), 0755); err != nil {
				t.Fatal(err)
			}
			command := exec.Command("sh", "../with-ios-simulator.sh", "owned-device", "sh", "-c", "exit 9")
			command.Env = append(os.Environ(), "PATH="+directory+":"+os.Getenv("PATH"), "SIM_LOG="+filepath.Join(directory, "log"))
			output, err := command.CombinedOutput()
			if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 9 {
				t.Fatalf("command failure was not preserved: %v %s", err, output)
			}
			log, err := os.ReadFile(filepath.Join(directory, "log"))
			if err != nil {
				t.Fatal(err)
			}
			if stopped := strings.Contains(string(log), "shutdown owned-device"); stopped == alreadyBooted {
				t.Fatalf("unexpected shutdown ownership: %s", log)
			}
		})
	}
}
