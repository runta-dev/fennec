package terminalstream

import "time"

// The package's tests were written for a 2 s heartbeat.
func init() { heartbeatIdle = 2 * time.Second }
