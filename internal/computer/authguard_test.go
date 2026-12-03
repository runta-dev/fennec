package computer

import (
	"context"
	"io"
	"testing"
)

func TestRefuseAuthURL(t *testing.T) {
	for _, address := range []string{
		"https://github.com/runta-dev/fennec",
		"https://example.com/docs",
		"https://example.com/login",
		"https://githubstatus.com",
		"https://github.com/loginfoo/repo",
		"not a url",
	} {
		if err := RefuseAuthURL(address); err != nil {
			t.Fatalf("refused %q: %v", address, err)
		}
	}
	for _, address := range []string{
		"https://github.com/login/device",
		"https://GitHub.com/login/device?user_code=ABCD",
		"https://www.github.com/login/oauth/authorize",
		"https://github.com/login",
		"https://github.com/sessions/two-factor",
		"https://github.com/device",
		"https://github.com/runta-dev/device",
		"https://microsoft.com/devicelogin",
		"https://login.microsoftonline.com/common/oauth2/deviceauth",
		"https://login.microsoftonline.com/x/devicecode",
		"https://google.com/device",
		"https://accounts.google.com/o/oauth2/auth",
		"https://accounts.google.com/signin/v2",
		"https://example.com/oauth/device",
		"https://example.com/device/activate",
		"https://example.com/device/",
		"https://login.tailscale.com/a/xyz",
		"https://example.com/activate?user_code=WDJB-MJHT",
		"https://example.com/a/user_code=1",
		"http://github.com/login/device",
		"https://github.com:443/login/device",
		"https://user@github.com/login/device",
		"https://github.com./login/device",
		"https://github.com//login/device",
		"https://github.com/x/../login/device",
		"https://github.com/%6cogin/device",
	} {
		if RefuseAuthURL(address) == nil {
			t.Fatalf("allowed %q", address)
		}
	}
}

func TestCommandStartRefusesAuthURLBeforeCallingService(t *testing.T) {
	// The home is empty, so a request to the service would fail differently.
	err := Command(context.Background(), t.TempDir(), []string{"start", "p", "https://github.com/login/device", "sign in"}, io.Discard)
	if err == nil || err.Error() != errAuthURL.Error() {
		t.Fatalf("err = %v", err)
	}
}
