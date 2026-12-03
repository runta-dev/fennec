package computer

import (
	"errors"
	"net/url"
	"path"
	"strings"
)

// errAuthURL is returned for sign-in and device-login pages: a queue session
// has only the access it was given and must stop and report a missing
// credential instead of completing a login (including through this browser).
var errAuthURL = errors.New("refused: this looks like a sign-in or device-login page. A queue session must not complete logins; stop and report the missing credential with `queue reply ... you`.")

// authRule matches one host (exact or any subdomain) and, when it lists
// paths, only those. A path in prefixes matches itself and anything below it;
// contains matches anywhere in the path. A rule with neither matches every
// path on the host.
type authRule struct {
	host     string
	prefixes []string
	contains []string
}

// authRules is the list of sign-in pages to refuse; extend it here.
var authRules = []authRule{
	{host: "github.com", prefixes: []string{"/login/device", "/login/oauth", "/login", "/sessions", "/device"}},
	{host: "microsoft.com", prefixes: []string{"/devicelogin"}},
	{host: "login.microsoftonline.com", contains: []string{"/devicecode", "/oauth2"}},
	{host: "google.com", prefixes: []string{"/device"}},
	{host: "accounts.google.com", prefixes: []string{"/o/oauth2", "/signin"}},
	{host: "login.tailscale.com"},
}

// authPathSuffixes are device-flow endpoints refused on any host.
var authPathSuffixes = []string{"/device", "/device/activate", "/oauth/device"}

// RefuseAuthURL returns an error when value is a sign-in or device-login
// page. Other values, including ones that are not http(s) URLs, return nil;
// ValidateURL rejects those separately.
func RefuseAuthURL(value string) error {
	value = strings.TrimSpace(value)
	lower := strings.ToLower(value)
	if decoded, err := url.PathUnescape(lower); err == nil {
		lower += " " + decoded
	}
	if strings.Contains(lower, "user_code=") {
		return errAuthURL
	}
	parsed, err := url.Parse(value)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return nil
	}
	if parsed.Query().Has("user_code") {
		return errAuthURL
	}
	host := strings.TrimSuffix(strings.ToLower(parsed.Hostname()), ".")
	// url.Parse has decoded the path; clean it so //, ./ and ../ cannot hide it.
	urlPath := strings.ToLower(parsed.Path)
	if urlPath == "" {
		urlPath = "/"
	}
	urlPath = path.Clean("/" + urlPath)
	for _, rule := range authRules {
		if host != rule.host && !strings.HasSuffix(host, "."+rule.host) {
			continue
		}
		if len(rule.prefixes) == 0 && len(rule.contains) == 0 {
			return errAuthURL
		}
		for _, prefix := range rule.prefixes {
			if urlPath == prefix || strings.HasPrefix(urlPath, prefix+"/") {
				return errAuthURL
			}
		}
		for _, part := range rule.contains {
			if strings.Contains(urlPath, part) {
				return errAuthURL
			}
		}
	}
	for _, suffix := range authPathSuffixes {
		if strings.HasSuffix(urlPath, suffix) {
			return errAuthURL
		}
	}
	return nil
}
