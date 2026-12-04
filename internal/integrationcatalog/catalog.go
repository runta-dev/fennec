// Package integrationcatalog names the direct tools each Integration exposes
// and loads optional project-local external CLI integrations.
package integrationcatalog

func Tools(service string) []string {
	switch service {
	case "discord":
		return []string{"discord web-read", "discord web-send"}
	case "linear":
		return []string{"linear issue", "linear issues"}
	case "notion":
		return []string{"notion read", "notion search"}
	case "github":
		return []string{"github issue", "github pr"}
	default:
		return nil
	}
}
