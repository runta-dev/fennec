package main

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestAgentDispatch(t *testing.T) {
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	for _, args := range [][]string{{"--help"}, {"stream", "--help"}, {"stop", "t1"}, {"create", "shell"}} {
		cmd := exec.CommandContext(t.Context(), binary, append([]string{"agent"}, args...)...)
		cmd.Env = []string{"HOME=" + home}
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		if args[len(args)-1] == "--help" {
			if err != nil || stderr.Len() > 0 || !strings.Contains(stdout.String(), "fennec-server agent") || !strings.Contains(stdout.String(), "follow-up") {
				t.Fatalf("help %v: %v %s %s", args, err, &stdout, &stderr)
			}
		} else if err == nil || stdout.Len() > 0 || stderr.Len() == 0 || strings.Contains(stderr.String(), "expected launch or attach") {
			t.Fatalf("%v: %v %s %s", args, err, &stdout, &stderr)
		}
	}
	if entries, err := os.ReadDir(home); err != nil || len(entries) != 0 {
		t.Fatalf("help or invalid request changed the home directory: %v, %v", entries, err)
	}
}
