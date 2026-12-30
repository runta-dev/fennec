package subscriptions

import (
	"context"
	"sync"
	"time"
)

type UsageResets struct {
	// Count is the resets left for the week's window (Codex: all of them;
	// Z.ai: its weekly ones).
	Count int `json:"count"`
	// FiveHour is Z.ai's resets of its five-hour window (FEN-653), shown
	// beside that window; 0 for Codex.
	FiveHour int `json:"five_hour,omitempty"`
	// Credit is the Codex credit a Reset spends; "" when Fennec can't spend
	// one (Z.ai's are spent on the vendor's page, never through Magpie).
	Credit string `json:"credit,omitempty"`
}

type UsageResetRequest struct {
	Provider  string `json:"provider"`
	Account   string `json:"account"`
	Credit    string `json:"credit"`
	Confirmed bool   `json:"confirmed"`
}

type UsageResetResult struct {
	Code  string `json:"code"`
	Usage Usage  `json:"usage"`
}

var usageResetMu sync.Mutex

var SpendUsageReset func(ctx context.Context, home, account, credit string) (string, error)

func (s Store) ResetSubscriptionUsage(ctx context.Context, in UsageResetRequest) (UsageResetResult, error) {
	if in.Provider != "codex" || in.Account == "" || in.Credit == "" || !in.Confirmed {
		return UsageResetResult{}, ErrInvalid
	}
	if !usageResetMu.TryLock() {
		return UsageResetResult{Code: "busy", Usage: s.SubscriptionUsage(ctx)}, nil
	}
	defer usageResetMu.Unlock()
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), 55*time.Second)
	defer cancel()
	current := usage.fresh(work, s.Accounts)
	valid := false
	for _, account := range current.Providers {
		if account.Provider == in.Provider && account.Account == in.Account && account.Error == "" && account.Resets != nil && account.Resets.Count > 0 && account.Resets.Credit == in.Credit {
			valid = true
		}
	}
	if !valid || current.Error != "" || SpendUsageReset == nil {
		return UsageResetResult{Code: "unavailable", Usage: current}, nil
	}
	code, err := SpendUsageReset(work, s.Home, in.Account, in.Credit)
	if err != nil {
		code = "unknown"
	}
	usage.askMagpieAgain("codex", in.Account)
	updated := usage.fresh(work, s.Accounts)
	return UsageResetResult{Code: code, Usage: updated}, nil
}

func (u *usageReader) fresh(ctx context.Context, snapshot *SubscriptionAccountSnapshot) Usage {
	for {
		u.mu.Lock()
		flight := u.flight
		if flight == nil {
			u.at = time.Time{}
			u.mu.Unlock()
			return u.readAccounts(ctx, snapshot)
		}
		u.mu.Unlock()
		select {
		case <-flight:
		case <-ctx.Done():
			return u.readAccounts(ctx, snapshot)
		}
	}
}
