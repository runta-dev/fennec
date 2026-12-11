package fenbaselink

import (
	"context"
	"errors"
	"fennec/fenbase"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func dashboardSettings(t *testing.T, address string) (Settings, func()) {
	t.Helper()
	gateway, config, closeAll := startTestSSHGateway(t)
	t.Cleanup(closeAll)
	return Settings{URI: "fennec://owner:password@" + address + "/default?ssh=fenbase@test.ssh.runta.xyz", DialSSH: func(ctx context.Context, gw fenbase.SSHGateway) (*ssh.Client, error) {
		return ssh.Dial("tcp", gateway, config)
	}}, closeAll
}

func TestDashboardForwardGateway(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/admin/" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			t.Error("origin and host diverged")
		}
		io.WriteString(w, "dashboard over SSH")
	}))
	defer upstream.Close()
	settings, _ := dashboardSettings(t, strings.TrimPrefix(upstream.URL, "http://"))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	forward, err := ForwardDashboard(ctx, settings)
	if err != nil {
		t.Fatal(err)
	}
	defer forward.Close()
	client := &http.Client{Timeout: 3 * time.Second}
	request, _ := http.NewRequest(http.MethodGet, forward.URL, nil)
	request.Header.Set("Origin", strings.TrimSuffix(forward.URL, "/admin/"))
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if string(body) != "dashboard over SSH" {
		t.Fatalf("body = %q", body)
	}
	request.Host = "attacker.example"
	response, err = client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusForbidden {
		t.Fatal(response.Status)
	}
	cancel()
	deadline := time.Now().Add(3 * time.Second)
	for {
		response, err = client.Get(forward.URL)
		if err != nil {
			break
		}
		response.Body.Close()
		if time.Now().After(deadline) {
			t.Fatal("listener survived cancellation")
		}
		time.Sleep(10 * time.Millisecond)
	}
	forward.Close() // idempotent
}

func TestDashboardForwardErrors(t *testing.T) {
	t.Run("gateway", func(t *testing.T) {
		settings := Settings{URI: "fennec://owner:password@127.0.0.1:7443/default?ssh=fenbase@test.ssh.runta.xyz", DialSSH: func(context.Context, fenbase.SSHGateway) (*ssh.Client, error) {
			return nil, errors.New("authentication refused")
		}}
		_, err := ForwardDashboard(context.Background(), settings)
		if err == nil || !strings.Contains(err.Error(), "connect dashboard SSH gateway") {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("dashboard unavailable", func(t *testing.T) {
		upstream := httptest.NewServer(http.NotFoundHandler())
		defer upstream.Close()
		settings, _ := dashboardSettings(t, strings.TrimPrefix(upstream.URL, "http://"))
		_, err := ForwardDashboard(context.Background(), settings)
		if err == nil || !strings.Contains(err.Error(), "HTTP 404") {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("disconnect", func(t *testing.T) {
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") }))
		defer upstream.Close()
		settings, disconnect := dashboardSettings(t, strings.TrimPrefix(upstream.URL, "http://"))
		forward, err := ForwardDashboard(context.Background(), settings)
		if err != nil {
			t.Fatal(err)
		}
		defer forward.Close()
		disconnect()
		select {
		case err := <-forward.Done:
			if err == nil || !strings.Contains(err.Error(), "disconnected") {
				t.Fatal(err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("disconnect not reported")
		}
	})
}
