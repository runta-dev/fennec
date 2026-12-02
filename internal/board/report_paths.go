package board

import "regexp"

var reportWorkspacePath = regexp.MustCompile(`(?:/root|/home/[A-Za-z0-9._-]+|~)/\.fen/[a-fA-F0-9]{32}/([^\s\x60<>"'\[\]()]+)`)
var reportWorkspaceLink = regexp.MustCompile(`\[([^\]\n]+)\]\((?:file://)?(?:/root|/home/[A-Za-z0-9._-]+|~)/\.fen/[a-fA-F0-9]{32}/[^\s)]+\)`)

func publicReportText(text string) string {
	text = reportWorkspaceLink.ReplaceAllString(text, "$1")
	return reportWorkspacePath.ReplaceAllString(text, "$1")
}
