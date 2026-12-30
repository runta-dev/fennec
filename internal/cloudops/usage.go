package cloudops

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"fennec/internal/magpieweb"
	"fennec/internal/setup"
	"fennec/internal/subscriptions"
)

func subscriptionUsage(ctx context.Context, home string, panel *magpieweb.Cloud, reset *subscriptions.UsageResetRequest) (json.RawMessage, error) {
	if panel == nil {
		panel = &magpieweb.Cloud{}
		defer panel.Close()
	}
	probe, cancel := context.WithTimeout(ctx, 3*time.Second)
	started := time.Now()
	data, err := panel.ProviderCall(probe, home, "GET", "/api/providers", nil)
	cancel()
	store := subscriptions.Store{Home: home}
	if err == nil {
		store.Accounts = providerAccounts(data, started)
	}
	result := subscriptions.UsageResetResult{Code: "unavailable"}
	if reset != nil && store.Accounts != nil {
		result, err = store.ResetSubscriptionUsage(ctx, *reset)
		if err != nil {
			return nil, err
		}
	} else {
		result.Usage = store.SubscriptionUsage(ctx)
	}
	addNativeUsage(ctx, home, &result.Usage)
	if reset == nil {
		return json.Marshal(result.Usage)
	}
	return json.Marshal(result)
}

func providerAccounts(data []byte, started time.Time) *subscriptions.SubscriptionAccountSnapshot {
	var report struct {
		FileError any `json:"fileError"`
		Providers []struct {
			ID      string `json:"id"`
			Off     bool   `json:"off"`
			Account struct {
				Agent  string `json:"agent"`
				User   string `json:"user"`
				Logins []struct {
					User string `json:"user"`
					On   *bool  `json:"on"`
				} `json:"logins"`
			} `json:"account"`
		} `json:"providers"`
	}
	if json.Unmarshal(data, &report) != nil || report.Providers == nil {
		return nil
	}
	switch report.FileError {
	case nil, false, "":
	default:
		return nil
	}
	providers := make(map[string]map[string]bool)
	for _, provider := range report.Providers {
		if provider.ID == "" {
			return nil
		}
		account := provider.Account
		var logins map[string]bool
		switch {
		case provider.Off:
			logins = map[string]bool{}
		case account.Logins != nil:
			logins = make(map[string]bool)
			for _, login := range account.Logins {
				user := strings.TrimSpace(login.User)
				logins[user] = logins[user] || login.On == nil || *login.On
			}
		case account.User != "":
			logins = map[string]bool{strings.TrimSpace(account.User): true}
		}
		providers[provider.ID] = logins
		agent := strings.TrimPrefix(account.Agent, "plugin:")
		if _, exists := providers[agent]; agent != "" && !exists {
			providers[agent] = logins
		}
	}
	return &subscriptions.SubscriptionAccountSnapshot{Started: started, Providers: providers}
}

func addNativeUsage(ctx context.Context, home string, result *subscriptions.Usage) {
	view, err := setup.NativeCloudAccount(home, "agy")
	if err != nil || view.Status != "signed_in" || len(view.Accounts) == 0 {
		return
	}
	for _, row := range result.Providers {
		if row.Provider == "agy" {
			return
		}
	}
	row := subscriptions.ProviderUsage{
		Provider: "agy", Name: "Antigravity CLI", Plan: view.Accounts[0].Subscription,
		Windows: []subscriptions.UsageWindow{},
	}
	if row.Plan == "Antigravity" {
		row.Plan = ""
	}
	if windows := agyUsage(ctx, home); len(windows) > 0 {
		row.Windows = windows
	}
	result.Providers = append(slices.Clip(result.Providers), row)
}
