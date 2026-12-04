package gateway

// UseUnitDirForTest makes other packages' tests read and write the service
// files in dir, never the computer's own, until restore is called.
func UseUnitDirForTest(dir string) (restore func()) {
	previous := testUnitDir
	testUnitDir = dir
	return func() { testUnitDir = previous }
}
