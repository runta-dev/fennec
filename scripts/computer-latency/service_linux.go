package main

import (
	"context"
	"fennec/internal/computer"
)

func runComputerService(ctx context.Context, home string) error { return computer.Serve(ctx, home) }
