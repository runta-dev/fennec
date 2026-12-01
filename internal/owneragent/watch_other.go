//go:build !linux

package owneragent

import "context"

// watchChannels needs inotify; elsewhere the runner polls.
func watchChannels(ctx context.Context, root string) <-chan string { return nil }
