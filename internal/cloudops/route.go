package cloudops

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fennec/internal/gateway"
	"fennec/internal/localssh"
	"fennec/internal/magpieweb"
	"fennec/internal/placement"
	"fennec/internal/runtime"
	"fennec/internal/setup"
	"fennec/internal/tailnet"
	"fmt"
	"path/filepath"
	"time"
)

// Operate validates one operation and hands it to the package that owns it.
func Operate(ctx context.Context, r *runtime.LocalRuntime, o Operation) (json.RawMessage, error) {
	return operate(ctx, r, o, nil)
}

func operate(ctx context.Context, r *runtime.LocalRuntime, o Operation, panel *magpieweb.Cloud) (json.RawMessage, error) {
	if err := o.Validate(); err != nil {
		return nil, err
	}
	switch o.Kind {
	case "usage":
		return subscriptionUsage(ctx, r.Home, panel, nil)
	case "usage_reset":
		return subscriptionUsage(ctx, r.Home, panel, o.UsageReset)
	case "connector_health":
		if err := localssh.ProbeMac(ctx, r.Home, *o.Health); err != nil {
			return nil, err
		}
		return json.RawMessage(`{"healthy":true}`), nil
	case "preparation_health":
		if err := setup.CheckPreparationHealth(ctx, r.Home, *o.Preparation); err != nil {
			return nil, err
		}
		return json.RawMessage(`{"healthy":true}`), nil
	case "system_metrics":
		return json.Marshal(runtime.CollectSystemMetrics())
	case "tailnet_status":
		var status tailnet.Status
		if o.Tailnet != nil && o.Tailnet.Probe && o.Tailnet.Wait {
			status = tailnet.ReadStatusProbed(ctx, r.Home)
		} else {
			status = tailnet.ReadStatus(ctx, r.Home, o.Tailnet != nil && o.Tailnet.Probe)
		}
		// Include the sessions running builds on each worker.
		placement.InUse(r.Home, &status)
		return json.Marshal(status)
	case "tailnet_login":
		return marshal(tailnet.StartLogin(ctx, r.Home))
	case "tailnet_logout":
		return marshal(tailnet.Logout(ctx, r.Home))
	case "tailnet_add":
		return marshal(tailnet.Add(ctx, r.Home, *o.Tailnet))
	case "tailnet_remove":
		return marshal(tailnet.Remove(ctx, r.Home, *o.Tailnet))
	case "tailnet_primary":
		return marshal(tailnet.SetPrimary(ctx, r.Home, *o.Tailnet))
	case "tailnet_this_mac":
		return marshal(tailnet.SetThisMacWork(ctx, r.Home, *o.Tailnet))
	case "cloud_agents":
		return json.Marshal(setup.CloudAgents(r.Home))
	case "reconfigure_runtime":
		return marshal(setup.ReconfigureRuntime(ctx, r.Home, *o.Configuration))
	case "native_account":
		return marshal(setup.NativeCloudAccount(r.Home, o.NativeModel.Agent))
	case "native_account_logout":
		return marshal(setup.ClearCloudNativeAccount(ctx, r.Home, o.NativeModel.Agent))
	case "native_login_status", "native_login_cancel":
		return nativeLogin(ctx, r, o)
	case "native_models", "native_model_set":
		if !setup.NativeAgent(r.Home, o.NativeModel.Agent) {
			return nil, fmt.Errorf("native models unavailable in gateway mode")
		}
		if o.Kind == "native_models" {
			if o.NativeModel.Refresh {
				if o.NativeModel.Agent != "codex" {
					return nil, fmt.Errorf("catalog refresh requires Codex")
				}
				if err := setup.RefreshCodexCatalog(ctx, r.Home); err != nil {
					return nil, err
				}
			}
			return marshal(setup.NativeModels(ctx, r.Home, o.NativeModel.Agent, true))
		}
		return marshal(setup.SetNativeModel(ctx, r.Home, *o.NativeModel))
	// One Mac credential applied with the same rules and baseline as a full
	// sync, and the long-lived watch that reports cloud refreshes to the Mac.
	case "native_credential_set":
		result, err := setup.ApplyNativeCredential(ctx, r.Home, *o.Credential)
		// The gateway offers this agent's account once it is signed in here.
		setup.NoticeModelLists(r.Home)
		return marshal(result, err)
	case "native_credential_watch":
		return marshal(setup.WatchNativeCredentials(ctx, r.Home, *o.CredentialWatch))
	case "model_catalog":
		// A list fetched since the last read reaches the gateway now, not
		// up to a minute later (FEN-1285).
		setup.NoticeModelLists(r.Home)
		return marshal(setup.LocalGatewayModels(ctx))
	case "model_accounts":
		return marshal(setup.ApplyModelAccounts(ctx, r.Home, *o.Accounts))
	case "cloud_credential_prune":
		return marshal(setup.PruneCloudCredentials(ctx, r.Home, *o.CredentialScope))
	case "cloud_provider_remove":
		return marshal(setup.RemoveCloudProviderCredentials(ctx, r.Home, *o.ProviderRemoval))
	case "magpie_credentials_sync":
		report, err := setup.SyncMagpieCredentials(ctx, r.Home, o.MagpieCredentials)
		if err == nil && len(o.ShowProviders) > 0 {
			err = setup.ShowMagpieProviders(r.Home, o.ShowProviders)
		}
		return marshal(report, err)
	case "connector_prepare":
		return marshal(localssh.BootstrapExistingLink(ctx, r.Home, *o.Connector))
	case "enable_agent_sync":
		started := time.Now()
		report, err := setup.SyncMagpieCredentials(ctx, r.Home, o.MagpieCredentials)
		if err != nil {
			return nil, err
		}
		if err := setup.ShowMagpieProviders(r.Home, o.ShowProviders); err != nil {
			return nil, err
		}
		synced := time.Now()
		results, err := setup.EnableCloudAgent(ctx, r.Home, o.Routes[0])
		if err != nil {
			return nil, err
		}
		return json.Marshal(map[string]any{"migration": report, "results": results, "timings_ms": map[string]float64{"credential_sync": float64(synced.Sub(started).Microseconds()) / 1000, "configuration": float64(time.Since(synced).Microseconds()) / 1000}})
	case "enable_agent":
		return marshal(setup.EnableCloudAgent(ctx, r.Home, o.Routes[0]))
	case "reconcile_routes":
		if len(o.MagpieCredentials) > 0 {
			if _, err := setup.SyncMagpieCredentials(ctx, r.Home, o.MagpieCredentials); err != nil {
				return nil, err
			}
		}
		return marshal(setup.ReconcileLocalRoutes(ctx, r.Home, o.Routes))
	case "list":
		return List(ctx, r)
	case "list_wait":
		return ListWait(ctx, r, o.Since, time.Duration(o.WaitMS)*time.Millisecond)
	case "launch":
		return marshal(r.Launch(ctx, *o.Launch))
	case "stop":
		return marshal(r.Stop(ctx, o.Address, o.SessionID))
	case "read", "peek":
		return r.Read(ctx, o.Address, o.SessionID, o.Kind == "peek")
	case "subagents":
		return marshal(r.Subagents(ctx, o.Address, o.SessionID, o.SubagentID))
	case "send":
		return r.Send(ctx, o.Address, o.SessionID, o.Text)
	}
	return nil, fmt.Errorf("unsupported operation")
}

// List is the session listing plus the cloud's account and gateway state,
// which every client shows next to its sessions.
func List(ctx context.Context, r *runtime.LocalRuntime) (json.RawMessage, error) {
	raw, err := r.List(ctx)
	if err != nil {
		return nil, err
	}
	var listing map[string]json.RawMessage
	if err := json.Unmarshal(raw, &listing); err != nil {
		return nil, err
	}
	if accounts, e := setup.SelectedNativeLogins(r.Home); e == nil && len(accounts) > 0 {
		listing["native_accounts"], _ = json.Marshal(accounts)
	}
	listing["gateway"], _ = json.Marshal(map[string]string{"status": gateway.ReadState(r.Home).Status})
	return json.Marshal(listing)
}

// listWaitPoll is how often a held list_wait re-lists, here on the cloud.
const listWaitPoll = 500 * time.Millisecond

// ListWait is List with a "stamp" naming its contents, held until the stamp
// differs from since or wait has passed (FEN-468: the Mac re-listed every
// 2-5 s through its daemon; now it holds one request open and hears a change
// within listWaitPoll).
func ListWait(ctx context.Context, r *runtime.LocalRuntime, since string, wait time.Duration) (json.RawMessage, error) {
	deadline := time.Now().Add(wait)
	for {
		raw, err := List(ctx, r)
		if err != nil {
			return nil, err
		}
		digest := sha256.Sum256(raw)
		stamp := hex.EncodeToString(digest[:16])
		if stamp != since || !time.Now().Before(deadline) || ctx.Err() != nil {
			var listing map[string]json.RawMessage
			if err := json.Unmarshal(raw, &listing); err != nil {
				return nil, err
			}
			listing["stamp"], _ = json.Marshal(stamp)
			return json.Marshal(listing)
		}
		select {
		case <-ctx.Done():
		case <-time.After(min(listWaitPoll, time.Until(deadline))):
		}
	}
}

func nativeLogin(ctx context.Context, r *runtime.LocalRuntime, o Operation) (json.RawMessage, error) {
	terminal, err := r.Terminal(ctx, o.Address, o.Login.ID)
	if err != nil {
		return nil, err
	}
	if o.Kind == "native_login_cancel" {
		if err := setup.CancelNativeLogin(ctx, r.Home, *o.Login); err != nil {
			root, selected, readErr := setup.NativeAccountRoot(r.Home, o.Login.Agent)
			if readErr == nil && selected && filepath.Base(root) == o.Login.ID {
				return json.Marshal(map[string]bool{"signed_in": true})
			}
			return nil, err
		}
		if _, err := r.Stop(ctx, o.Address, o.Login.ID); err != nil {
			return nil, err
		}
		if err := setup.DiscardNativeLogin(ctx, r.Home, *o.Login); err != nil {
			return nil, err
		}
		return json.Marshal(map[string]bool{"canceled": true})
	}
	if terminal.State != "live" && terminal.State != "finished" {
		return nil, fmt.Errorf("login terminal state unavailable")
	}
	root, selected, err := setup.NativeAccountRoot(r.Home, o.Login.Agent)
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"signed_in": selected && filepath.Base(root) == o.Login.ID, "running": terminal.State == "live", "agent": o.Login.Agent, "session_id": o.Login.ID})
}

func marshal[T any](value T, err error) (json.RawMessage, error) {
	if err != nil {
		return nil, err
	}
	return json.Marshal(value)
}

// Operator binds Operate to one runtime, for terminalstream's server.
func Operator(r *runtime.LocalRuntime) func(context.Context, Operation) (json.RawMessage, error) {
	return OperatorWithPanel(r, nil)
}

func OperatorWithPanel(r *runtime.LocalRuntime, panel *magpieweb.Cloud) func(context.Context, Operation) (json.RawMessage, error) {
	return func(ctx context.Context, o Operation) (json.RawMessage, error) { return operate(ctx, r, o, panel) }
}
