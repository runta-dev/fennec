//go:build !windows

package diskguard

import (
	"fmt"
	"math"

	"golang.org/x/sys/unix"
)

// DiskStats holds filesystem usage for a mount point.
type DiskStats struct {
	TotalMB uint64
	UsedMB  uint64
	AvailMB uint64
	UsePct  int
}

func defaultDiskUsage(path string) (DiskStats, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return DiskStats{}, fmt.Errorf("statfs %s: %w", path, err)
	}
	bsize := uint64(st.Bsize)
	total := st.Blocks * bsize
	free := st.Bfree * bsize
	avail := st.Bavail * bsize
	used := total - free
	// Match df(1): used / (used + avail), rounded up.
	denom := used + avail
	pct := 0
	if denom > 0 {
		pct = int(math.Ceil(float64(used) * 100.0 / float64(denom)))
		if pct > 100 {
			pct = 100
		}
	}
	const mib = 1024 * 1024
	return DiskStats{
		TotalMB: total / mib,
		UsedMB:  used / mib,
		AvailMB: avail / mib,
		UsePct:  pct,
	}, nil
}
