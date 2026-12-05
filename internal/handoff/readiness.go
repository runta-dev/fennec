package handoff

type Check struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Passed bool   `json:"passed"`
}

func RequiredChecks() []Check {
	return []Check{
		{ID: "project", Label: "Project and uncommitted changes staged"},
		{ID: "tools", Label: "Required tools and services verified"},
		{ID: "authorization", Label: "Scoped cloud authorization approved"},
		{ID: "offline", Label: "Validation passed with connector disabled"},
		{ID: "budget", Label: "Execution budget enforced"},
	}
}

