package cli

import (
	"archive/zip"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"fennec/internal/account"
	"fennec/internal/control"
	"fennec/internal/controlplane"
	"fennec/internal/telemetry"
	"fennec/internal/telemetry/telemetrytest"
)

func TestLogsExportCarriesTelemetryIDs(t *testing.T) {
	telemetrytest.Start(t)
	id := telemetry.Current()
	if id.InstallID == "" || id.SessionID == "" {
		t.Fatalf("identity: %+v", id)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := &controlplane.Controller{Account: account.New(ctx, serviceCredentials{}, ""), Additional: map[string]control.Handler{}}
	home := t.TempDir()
	installLogExport(home, "/Applications/Fennec.app/Contents/MacOS/fen", c)
	value, err := c.Handlers()["logs.export"](ctx, json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	archive, err := zip.OpenReader(value.(map[string]string)["path"])
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	text := ""
	for _, f := range archive.File {
		if f.Name == "telemetry.txt" {
			r, _ := f.Open()
			data, _ := io.ReadAll(r)
			r.Close()
			text = string(data)
		}
	}
	if !strings.Contains(text, "install_id: "+id.InstallID) || !strings.Contains(text, "session_id: "+id.SessionID) {
		t.Fatalf("telemetry.txt = %q", text)
	}

	t.Setenv("FENNEC_TELEMETRY", "off")
	telemetry.Configure(telemetry.Options{Home: t.TempDir(), Client: "menubar", Version: "0.5.40"})
	if entry := string(telemetryExportEntry().Data); !strings.HasPrefix(entry, "telemetry: off") || strings.Contains(entry, "install_id") {
		t.Fatalf("off: %q", entry)
	}
}
