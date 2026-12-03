//go:build !linux

package main

import (
	"context"
	"errors"
)

func runComputerService(context.Context, string) error {
	return errors.New("the computer service runs on the cloud computer")
}
