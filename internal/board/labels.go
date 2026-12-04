package board

// ProjectLabel is the terminal label naming the project of the thread a
// terminal runs (FEN-749).
const ProjectLabel = "fennec.project"

// LabelProject is the project a terminal's labels name, if any.
func LabelProject(labels map[string]string) string {
	return labels[ProjectLabel]
}
