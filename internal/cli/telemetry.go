package cli

import (
	"context"
	"encoding/json"
	"fennec/internal/applog"
	"fmt"
	"io"
	"slices"
	"time"

	"fennec/internal/control"
	"fennec/internal/telemetry"
	"fennec/internal/updater"
)

// startTelemetry configures anonymous telemetry for this daemon
// (docs/telemetry.md) and records app_started. Inside Fennec.app it reports
// as the menu bar app; elsewhere as the fen command line.
func startTelemetry(home, executable string) {
	bundle := updater.BundlePath(executable)
	client := "cli"
	if bundle != "" {
		client = "menubar"
	}
	telemetry.Configure(telemetry.Options{Home: home, Client: client, Version: updater.BundleVersion(bundle)})
	telemetry.Record("app_started", nil)
}

// recordTelemetry is telemetry.record: the menu bar panel and the Desktop
// window hand their events to this service, which adds the common fields and
// sends them (or drops them while telemetry is off). The receiver drops any
// field that is not in telemetry-schema.json; only these clients may ask.
func recordTelemetry(_ context.Context, raw json.RawMessage) (any, error) {
	var request struct {
		Client string           `json:"client"`
		Event  string           `json:"event"`
		Fields telemetry.Fields `json:"fields"`
	}
	if json.Unmarshal(raw, &request) != nil || request.Event == "" || !slices.Contains([]string{"menubar", "desktop"}, request.Client) {
		return nil, &control.Fault{Code: "invalid_params", Message: "Invalid telemetry event"}
	}
	telemetry.RecordFrom(request.Client, request.Event, request.Fields)
	return map[string]bool{"recorded": telemetry.Enabled()}, nil
}

// telemetryStatus is telemetry.status: whether telemetry is on and the IDs a
// person can quote in a bug report (docs/telemetry.md).
func telemetryStatus(context.Context, json.RawMessage) (any, error) {
	return telemetry.Current(), nil
}

// telemetryExportEntry is telemetry.txt in the exported logs: the install
// and session IDs, so a bug report can be matched to its anonymous events.
// They only reach us when the person sends the file.
func telemetryExportEntry() applog.Entry {
	id := telemetry.Current()
	text := "telemetry: off (nothing is sent and no install ID is kept)\n"
	if id.Enabled {
		text = fmt.Sprintf("telemetry: on\ninstall_id: %s\nsession_id: %s\n\nThese IDs are not linked to your account. Sending this file is what lets us find\nthe anonymous usage events from this Mac (docs/telemetry.md).\n", id.InstallID, id.SessionID)
	}
	return applog.Entry{Name: "telemetry.txt", Data: []byte(text)}
}

// fenTelemetryCommand is `fen telemetry [status|on|off]`: the same switch as
// the menu bar app's Settings, and the IDs to quote in a bug report.
func fenTelemetryCommand(args []string, output io.Writer) error {
	usage := fmt.Errorf("usage: fen telemetry [status|on|off]")
	if len(args) > 1 || len(args) == 1 && args[0] != "status" && args[0] != "on" && args[0] != "off" {
		return usage
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := ensureControl(ctx); err != nil {
		return err
	}
	socket, err := controlSocket()
	if err != nil {
		return err
	}
	client := control.Client{Socket: socket}
	if len(args) == 1 && args[0] != "status" {
		if err := client.Call(ctx, "settings.set", map[string]any{"telemetry": args[0] == "on"}, nil); err != nil {
			return err
		}
	}
	var view struct {
		ForcedOff bool `json:"telemetry_forced_off"`
	}
	if err := client.Call(ctx, "settings.get", nil, &view); err != nil {
		return err
	}
	var id telemetry.Identity
	if err := client.Call(ctx, "telemetry.status", nil, &id); err != nil {
		return err
	}
	return json.NewEncoder(output).Encode(map[string]any{"telemetry": id.Enabled, "off_by_environment": view.ForcedOff, "install_id": id.InstallID, "session_id": id.SessionID})
}
