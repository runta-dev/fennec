package wrapped

import "fennec/internal/agentpath"

// InDownloads lets automatic discovery skip the protected folder before probing it.
func InDownloads(home, path string) bool { return agentpath.InDownloads(home, path) }
