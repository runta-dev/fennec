package cli

import (
	"context"
	"encoding/json"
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

// fenTelemetryCommand is `fen telemetry [on|off]`: the same switch as the
// menu bar app's Settings (docs/telemetry.md).
func fenTelemetryCommand(args []string, output io.Writer) error {
	usage := fmt.Errorf("usage: fen telemetry [on|off]")
	if len(args) > 1 || len(args) == 1 && args[0] != "on" && args[0] != "off" {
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
	var view struct {
		Telemetry bool `json:"telemetry"`
		ForcedOff bool `json:"telemetry_forced_off"`
	}
	if len(args) == 0 {
		err = client.Call(ctx, "settings.get", nil, &view)
	} else {
		err = client.Call(ctx, "settings.set", map[string]any{"telemetry": args[0] == "on"}, &view)
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(output).Encode(map[string]any{"telemetry": view.Telemetry, "off_by_environment": view.ForcedOff})
}
