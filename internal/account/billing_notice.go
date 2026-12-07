package account

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

func (m *Manager) SetBillingNoticePath(path string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.noticePath = path
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var notices map[string]map[string]bool
	if err := json.Unmarshal(data, &notices); err != nil {
		return err
	}
	m.noticeDismissals = notices
	return nil
}

func (m *Manager) saveBillingNoticeLocked(identity, stage string) error {
	notices := make(map[string]map[string]bool, len(m.noticeDismissals)+1)
	for account, stages := range m.noticeDismissals {
		notices[account] = make(map[string]bool, len(stages))
		for name, dismissed := range stages {
			notices[account][name] = dismissed
		}
	}
	if notices[identity] == nil {
		notices[identity] = make(map[string]bool)
	}
	notices[identity][stage] = true
	if m.noticePath != "" {
		data, err := json.Marshal(notices)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(m.noticePath), 0700); err != nil {
			return err
		}
		file, err := os.CreateTemp(filepath.Dir(m.noticePath), ".billing-notices-*")
		if err != nil {
			return err
		}
		defer os.Remove(file.Name())
		_, writeErr := file.Write(data)
		closeErr := file.Close()
		if err := errors.Join(writeErr, closeErr); err != nil {
			return err
		}
		if err := os.Rename(file.Name(), m.noticePath); err != nil {
			return err
		}
	}
	m.noticeDismissals = notices
	return nil
}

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
	return m.saveBillingNoticeLocked(identity, stage)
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
