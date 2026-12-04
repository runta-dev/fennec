//go:build !linux

package clocksync

import "context"

// Ensure enables KVM PTP clock synchronization on Linux cloud computers.
func Ensure(context.Context) error { return nil }
