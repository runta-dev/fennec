package main

import (
	"crypto/sha256"
	"encoding/json"
	"fennec/internal/updater"
	"fmt"
	"io"
	"os"
	"testing"
)

func TestTerminalVersionCommand(t *testing.T) {
	previous, args, stdout := updater.BuildVersion, os.Args, os.Stdout
	t.Cleanup(func() { updater.BuildVersion, os.Args, os.Stdout = previous, args, stdout })
	output, err := os.CreateTemp(t.TempDir(), "version")
	if err != nil {
		t.Fatal(err)
	}
	defer output.Close()
	updater.BuildVersion, os.Args, os.Stdout = "0.5.37", []string{"fennec-terminal", "version"}, output
	if code, err := run(); code != 0 || err != nil {
		t.Fatal(code, err)
	}
	if _, err := output.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	var info struct{ Version, SHA256 string }
	if err := json.NewDecoder(output).Decode(&info); err != nil {
		t.Fatal(err)
	}
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	digest := sha256.New()
	if _, err := io.Copy(digest, file); err != nil {
		t.Fatal(err)
	}
	if info.Version != "0.5.37" || info.SHA256 != fmt.Sprintf("%x", digest.Sum(nil)) {
		t.Fatalf("unexpected version output %+v", info)
	}
}
