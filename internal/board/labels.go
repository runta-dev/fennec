package board

// ProjectLabel is the terminal label naming the project of the thread a
// terminal runs (FEN-749).
const ProjectLabel = "fennec.project"

// legacyProjectLabel is ProjectLabel on terminals started before FEN-879.
// Remove once no such terminal runs.
const legacyProjectLabel = "fennec.queue"

// LabelProject is the project a terminal's labels name, if any.
func LabelProject(labels map[string]string) string {
	if project := labels[ProjectLabel]; project != "" {
		return project
	}
	return labels[legacyProjectLabel]
}
