//go:build darwin

package updater

import (
	"context"
	"fennec/internal/installation"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestLiveR2UpdateWithoutGitHub(t *testing.T) {
	if os.Getenv("FENNEC_LIVE_R2_INSTALL") != "1" {
		t.Skip("requires live release archives and macOS signature verification")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.MkdirTemp(home, ".fennec-r2-update-test-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	var githubCalls atomic.Int32
	transport := feedTransport(func(request *http.Request) (*http.Response, error) {
		if request.URL.Host != "runfennec.com" {
			githubCalls.Add(1)
			return feedResponse(http.StatusForbidden, "GitHub blocked for update acceptance"), nil
		}
		return http.DefaultTransport.RoundTrip(request)
	})
	client := &http.Client{Transport: transport, Timeout: 30 * time.Second}
	oldVersion := "0.5.35"
	name := AppAssetName(oldVersion, "arm64")
	base := DefaultR2BaseURL + "/v" + oldVersion
	sums, err := fetchSHA256Sums(ctx, client, base+"/SHA256SUMS")
	if err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(root, name)
	if err := downloadVerifiedAsset(ctx, transport, Asset{Name: name, URL: base + "/" + name, SHA256: sums[name]}, archive, progressOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := unpackArchive(ctx, archive, filepath.Join(root, "installed")); err != nil {
		t.Fatal(err)
	}
	installed := filepath.Join(root, "installed", "Fennec.app")
	if BundleVersion(installed) != oldVersion {
		t.Fatalf("unexpected baseline version %s", BundleVersion(installed))
	}
	if err := VerifySameSigner(ctx, installed, installed); err != nil {
		t.Fatal(err)
	}
	t.Logf("Verified signed baseline %s; checking and staging the R2 update", oldVersion)
	service := NewService(Config{
		Bundle: installed, Arch: "arm64", HTTPClient: client, Transport: transport,
		Feed: func() string { return DefaultFeedURL },
		ApplyUpdate: func(ctx context.Context, staged, destination string) error {
			if !strings.HasPrefix(destination, root+string(os.PathSeparator)) {
				t.Fatalf("installation escaped test directory: %s", destination)
			}
			ops := installation.SystemOperations()
			ops.StopUI = nil
			ops.OpenUI = nil
			_, err := installation.Install(ctx, staged, destination, true, ops)
			return err
		},
	})
	snapshot := service.Check(ctx, true)
	if snapshot.State != "ready" || !Newer(snapshot.Latest, oldVersion) {
		t.Fatalf("update did not stage: %+v", snapshot)
	}
	t.Logf("Verified staged update %s; applying the transactional installation", snapshot.Latest)
	if _, err := service.Install(ctx); err != nil {
		t.Fatal(err)
	}
	if BundleVersion(installed) != snapshot.Latest {
		t.Fatalf("installed %s, want %s", BundleVersion(installed), snapshot.Latest)
	}
	if err := VerifySameSigner(ctx, installed, installed); err != nil {
		t.Fatal(err)
	}
	if githubCalls.Load() != 0 {
		t.Fatalf("normal update tried %d requests outside runfennec.com", githubCalls.Load())
	}
	t.Logf("R2-only update %s -> %s completed in an isolated directory; SHA256, strict codesign, same signer, transactional install passed; GitHub requests: 0", oldVersion, snapshot.Latest)
}
