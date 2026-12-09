package cli

import (
	"context"
	"encoding/json"
	"fennec/internal/cloudops"
	"fennec/internal/control"
	"fennec/internal/controlplane"
	"fennec/internal/setup"
	"fennec/internal/terminalstream"
	"fmt"
	"log"
	"path/filepath"
	"time"
)

type confirmedSyncResult struct {
	Migration setup.CredentialMigrationReport `json:"migration"`
	Results   []setup.RouteResult             `json:"results"`
	Timings   map[string]float64              `json:"timings_ms"`
}

func decodeConfirmedSync(raw json.RawMessage, route setup.AgentRoute, count int) (confirmedSyncResult, error) {
	var result confirmedSyncResult
	if json.Unmarshal(raw, &result) != nil || result.Migration.Received != count || len(result.Results) != 1 || result.Results[0].Agent != route.Agent || result.Results[0].Model != route.Model {
		return result, fmt.Errorf("cloud agent configuration was not confirmed")
	}
	return result, nil
}
func (s *daemonServices) syncConfirmedAgent(ctx context.Context, epoch uint64, user string, route setup.AgentRoute, files map[string]string, transport *terminalstream.Transport, c *controlplane.Controller) (bool, error) {
	s.mu.Lock()
	runtimeID, current := s.config.RuntimeID, s.epoch
	s.mu.Unlock()
	if current != epoch || runtimeID == "" {
		return false, &control.Fault{Code: "not_ready", Message: "Cloud computer changed"}
	}
	started := time.Now()
	raw, metrics, err := transport.OperateMeasured(ctx, cloudops.Operation{Kind: "enable_agent_sync", Routes: []setup.AgentRoute{route}, MagpieCredentials: files, ShowProviders: importedMagpieProviders(files)})
	log.Printf("agent enable: agent=%s stage=sync_and_configure elapsed_ms=%d timings_ms=%v error=%v", route.Agent, time.Since(started).Milliseconds(), metrics, err)
	if err != nil {
		return false, err
	}
	result, err := decodeConfirmedSync(raw, route, len(files))
	if err != nil {
		return false, err
	}
	s.mu.Lock()
	current, currentRuntime := s.epoch, s.config.RuntimeID
	s.mu.Unlock()
	if current != epoch || currentRuntime != runtimeID {
		return false, &control.Fault{Code: "not_ready", Message: "Cloud computer changed"}
	}
	log.Printf("agent enable: agent=%s stage=cloud_segments timings_ms=%v", route.Agent, result.Timings)
	if result.Results[0].Status == "model_unavailable" {
		return false, nil
	}
	if result.Results[0].Status != "configured" {
		return false, &control.Fault{Code: result.Results[0].Status, Message: "Cloud model configuration failed"}
	}
	if err := setup.SaveModelPreference(filepath.Join(s.home, ".config/fennec"), user, route.Agent, route.Model); err != nil {
		return false, err
	}
	s.mergeAndPublishRouteResult(epoch, runtimeID, c, result.Results[0])
	return true, nil
}
