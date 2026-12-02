//go:build !linux

package diskguard

func defaultActivePaths() []string {
	return nil
}

func defaultProcRunning(names ...string) bool {
	return false
}
