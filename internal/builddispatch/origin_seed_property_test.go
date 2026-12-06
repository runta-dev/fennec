package builddispatch

import (
	"fmt"
	"math/rand"
	"path/filepath"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// A worker seeds its mirror from the checkout's origin exactly when that
// origin is a network URL without credentials, and a URL carrying a password
// or token never reaches the worker's command.
func TestPropertyWorkersSeedFromCredentialFreeOrigins(t *testing.T) {
	repo := filepath.Join(t.TempDir(), "checkout")
	newFixtureRepo(t, repo)
	gitFixture(t, repo, "remote", "add", "origin", "https://example.com/seed.git")
	proptest.Run(t, 12, func(t *testing.T, r *rand.Rand) {
		host := strings.ToLower(proptest.Word(r, 10)) + proptest.Pick(r, ".com", ".dev", ".example.test")
		path := proptest.Word(r, 10) + "/" + proptest.Word(r, 10) + proptest.Pick(r, "", ".git")
		secret := "tok-" + proptest.Word(r, 16)
		public := r.Intn(2) == 0
		var url string
		if public {
			url = proptest.Pick(r, "https://"+host+"/"+path, fmt.Sprintf("https://%s:%d/%s", host, 1+r.Intn(65535), path), "git@"+host+":"+path, "ssh://git@"+host+"/"+path)
		} else {
			url = proptest.Pick(r, "https://user:"+secret+"@"+host+"/"+path, "https://"+secret+"@"+host+"/"+path, "https://"+host+"/"+path+"?token="+secret, "ssh://"+secret+"@"+host+"/"+path, filepath.Join(t.TempDir(), path), "file:///"+path)
		}
		gitFixture(t, repo, "remote", "set-url", "origin", url)
		var sent strings.Builder
		for _, argv := range workerCommands(t, repo) {
			sent.WriteString(strings.Join(argv, " ") + "\n")
		}
		if seeds := strings.Contains(sent.String(), url); seeds != public {
			t.Fatalf("origin %q (public=%v) sent:\n%s", url, public, sent.String())
		}
		if strings.Contains(sent.String(), secret) {
			t.Fatalf("credential origin %q reached the worker:\n%s", url, sent.String())
		}
	})
}
