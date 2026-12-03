//go:build !linux

package main

import "fmt"

func computerUseBench(args []string) error {
	return fmt.Errorf("computer-use benchmark runs on Linux cloud computers only")
}
