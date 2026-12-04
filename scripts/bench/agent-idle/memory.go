package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
)

func writeCgroup(path, value string) error {
	descriptor, err := syscall.Open(path, syscall.O_WRONLY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer syscall.Close(descriptor)
	_, err = syscall.Write(descriptor, []byte(value))
	return err
}

type Mapping struct {
	RSSKiB     int64
	PSSKiB     int64
	PrivateKiB int64
	SwapKiB    int64
}

func processCost(root int, known map[int]string) (float64, int64) {
	processes := descendants(root, known)
	var ticks, faults int64
	for pid := range known {
		ticks += processes[pid].UserTicks + processes[pid].SystemTicks
		faults += processes[pid].MajorFaults
	}
	return float64(ticks) / 100, faults
}

func memoryMappings(pid int, executable string) map[string]Mapping {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/smaps", pid))
	if err != nil {
		return nil
	}
	result := map[string]Mapping{}
	category := ""
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 5 && strings.Contains(fields[0], "-") && len(fields[1]) == 4 {
			path := ""
			if len(fields) > 5 {
				path = strings.Join(fields[5:], " ")
			}
			switch {
			case strings.Contains(path, "stack"):
				category = "stack"
			case path == "[heap]":
				category = "native_heap_arena"
			case path == executable && strings.Contains(fields[1], "x"):
				category = "executable_code"
			case path == executable:
				category = "executable_data"
			case path == "" || strings.HasPrefix(path, "[anon"):
				if strings.Contains(fields[1], "x") {
					category = "anonymous_executable_JIT_or_wasm"
				} else {
					category = "anonymous_data_JS_native_or_wasm"
				}
			case strings.Contains(path, ".so"):
				category = "shared_libraries"
			default:
				category = "other_mappings"
			}
			continue
		}
		if category == "" || len(fields) < 2 {
			continue
		}
		value, _ := strconv.ParseInt(fields[1], 10, 64)
		mapping := result[category]
		switch fields[0] {
		case "Rss:":
			mapping.RSSKiB += value
		case "Pss:":
			mapping.PSSKiB += value
		case "Private_Clean:", "Private_Dirty:":
			mapping.PrivateKiB += value
		case "Swap:":
			mapping.SwapKiB += value
		}
		result[category] = mapping
	}
	return result
}
