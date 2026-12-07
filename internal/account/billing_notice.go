package account

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"time"
)

func (m *Manager) DismissBillingNotice(ctx context.Context, stage string) error {
	if stage != "low" && stage != "critical" && stage != "plan_ending" {
		return fmt.Errorf("this notice cannot be dismissed")
	}
	billing, err := m.Billing(ctx)
	if err != nil {
		return err
	}
	identity, _ := billing["billing_identity"].(string)
	if identity == "" || billing["billing_notice"] != stage {
		return fmt.Errorf("billing notice changed")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.noticeDismissals == nil {
		m.noticeDismissals = make(map[string]map[string]bool)
	}
	if m.noticeDismissals[identity] == nil {
		m.noticeDismissals[identity] = make(map[string]bool)
	}
	m.noticeDismissals[identity][stage] = true
	return nil
}

func addBillingNotice(result, account, usage map[string]any, now time.Time) {
	result["billing_notice"] = ""
	balance, known := parseMinorUnits(result["balance"])
	plan, _ := result["plan"].(string)
	state, _ := result["access_state"].(string)
	reason, _ := result["restriction_reason"].(string)
	if state == "restricted" && reason == "manual" {
		result["billing_notice"] = "manual"
		return
	}
	if state == "restricted" && reason == "payment_failed" {
		result["billing_notice"] = "payment_failed"
		return
	}
	if !known || result["currency"] != "USD" {
		return
	}
	var spent int64
	rows, _ := usage["daily_usage"].([]any)
	today := now.UTC().Truncate(24 * time.Hour)
	for _, raw := range rows {
		row, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		date, _ := row["date"].(string)
		day, err := time.Parse("2006-01-02", date)
		if err != nil || day.Before(today.AddDate(0, 0, -7)) || !day.Before(today) {
			continue
		}
		cost, ok := parseMinorUnits(row["total_cost_minor"])
		if ok && cost > 0 {
			spent += cost
		}
	}
	hours := math.Inf(1)
	if balance <= 0 {
		hours = 0
		result["balance_hours"] = int64(0)
	}
	if spent > 0 && usage["freshness"] != "unavailable" {
		hours = math.Max(0, float64(balance)*168/float64(spent))
		result["balance_hours"] = int64(math.Ceil(hours))
	}
	if plan != "" {
		exhausted := account["plan_exhausted"] == true
		if allowances, ok := result["plan_allowances"].([]map[string]any); ok {
			for _, allowance := range allowances {
				remaining, _ := allowance["remaining"].(string)
				if quantity, err := strconv.ParseFloat(remaining, 64); err == nil && quantity <= 0 {
					exhausted = true
				}
			}
		}
		if balance <= 0 && exhausted {
			result["billing_notice"] = "plan_exhausted"
		} else if result["plan_cancel_at_period_end"] == true && hours <= 72 {
			result["billing_notice"] = "plan_ending"
		}
		return
	}
	switch {
	case balance <= 0:
		result["billing_notice"] = "exhausted"
	case balance <= 200 || hours <= 12:
		result["billing_notice"] = "critical"
	case balance <= 1000 || hours <= 72:
		result["billing_notice"] = "low"
	}
}
