package agent

type Harness struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Protocol string `json:"protocol"`
	Host     string `json:"host"`
}

func HarnessCatalog() []Harness {
	items := panelList(nil, nil)
	result := make([]Harness, 0, len(items))
	for _, item := range items {
		protocol, host := "acp", "multi-session"
		switch item.ID {
		case "codex", CodexDesktopID:
			protocol = "codex"
		case "claude":
			protocol, host = "claude", "single-session"
		case "pi":
			protocol, host = "pi", "single-session (RPC); multi-session SDK requires adapter"
		case "zcode":
			protocol = "zcode"
		}
		result = append(result, Harness{item.ID, item.Name, protocol, host})
	}
	return result
}

func ConfigID(id string) string {
	if id == CodexDesktopID {
		return "codex"
	}
	return id
}
