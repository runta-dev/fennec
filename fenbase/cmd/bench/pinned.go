package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func pinnedCommand(def definition) ([]string, []string, error) {
	binary, err := filepath.EvalSymlinks(def.Binary)
	if err != nil {
		return nil, nil, err
	}
	command := append([]string{binary}, def.Args...)
	paths := []string{filepath.Dir(binary)}
	if def.Protocol == "codex" {
		matches, _ := filepath.Glob(filepath.Join(filepath.Dir(filepath.Dir(binary)), "node_modules", "@openai", "codex-linux-x64", "vendor", "*", "bin", "codex"))
		if len(matches) == 1 {
			return append([]string{matches[0]}, def.Args...), []string{filepath.Dir(matches[0])}, nil
		}
	}
	if def.ID == "cursor" {
		command = append([]string{filepath.Join(filepath.Dir(binary), "node"), "--disable-sigusr1", filepath.Join(filepath.Dir(binary), "index.js")}, def.Args...)
		return command, paths, nil
	}
	file, err := os.Open(binary)
	if err != nil {
		return nil, nil, err
	}
	buffer := make([]byte, 1024)
	count, _ := file.Read(buffer)
	file.Close()
	if strings.HasPrefix(string(buffer[:count]), "#!") {
		node, err := exec.LookPath("node")
		if err != nil {
			return nil, nil, err
		}
		if def.ID == "zcode" {
			for _, line := range strings.Split(string(buffer[:count]), "\n") {
				fields := strings.Fields(line)
				if len(fields) == 4 && fields[0] == "exec" && filepath.IsAbs(fields[1]) && filepath.IsAbs(fields[2]) && fields[3] == `"$@"` {
					runtime, err := filepath.EvalSymlinks(fields[1])
					if err != nil {
						return nil, nil, err
					}
					return append([]string{runtime, fields[2]}, def.Args...), []string{filepath.Dir(runtime), filepath.Dir(fields[2])}, nil
				}
			}
			return nil, nil, fmt.Errorf("ZCode wrapper requires an explicit pinned node/script profile")
		}
		if !strings.Contains(strings.SplitN(string(buffer[:count]), "\n", 2)[0], "node") {
			return nil, nil, fmt.Errorf("unsupported script interpreter")
		}
		node, err = filepath.EvalSymlinks(node)
		if err != nil {
			return nil, nil, err
		}
		command = append([]string{node, binary}, def.Args...)
		paths = append(paths, filepath.Dir(node), filepath.Dir(filepath.Dir(binary)))
	}
	return command, paths, nil
}
