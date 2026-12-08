package account

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

type PlanPurchase struct {
	Plan                          string `json:"plan"`
	Checkout                      bool   `json:"checkout"`
	UpdateCard                    bool   `json:"update_card"`
	RequestID                     string `json:"request_id"`
	ExpectedUpgradeEffectiveAt    string `json:"expected_upgrade_effective_at,omitempty"`
	ExpectedUpgradeAmountDueCents *int64 `json:"expected_upgrade_amount_due_cents,omitempty"`
}

func (m *Manager) Plan(ctx context.Context) (map[string]any, error) {
	query, token, epoch, done, err := m.queryContext(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	endpoint := m.Endpoint()
	billing, err := m.billing(query, endpoint)
	if err != nil {
		return nil, err
	}
	if err := query.Err(); err != nil {
		return nil, err
	}
	result := map[string]any{"billing": billing}
	id, fallback, err := m.resolveBillingOrganization(query, token, endpoint, epoch)
	if err != nil {
		return nil, err
	}
	if fallback != nil {
		return fallback, nil
	}
	response, err := m.get(query, token, endpoint+"/v2/organizations/"+url.PathEscape(id)+"/billing/payment-method", epoch)
	if err != nil {
		if fallback, ok := classifyBillingHTTPFailure(err); ok {
			for key, value := range fallback {
				result[key] = value
			}
			return result, nil
		}
		return nil, err
	}
	if data, ok := response["data"].(map[string]any); ok {
		data, _ = data["payment_method"].(map[string]any)
		if brand, ok := data["brand"].(string); ok {
			if last4, ok := data["last4"].(string); ok && len(last4) == 4 {
				result["default_card"] = map[string]string{"brand": brand, "last4": last4}
			}
		}
	}
	return result, nil
}

func (m *Manager) PurchasePlan(parent context.Context, request PlanPurchase) (map[string]any, error) {
	if request.UpdateCard && (!request.Checkout || request.Plan != "") {
		return nil, fmt.Errorf("invalid payment method request")
	}
	if !request.UpdateCard && request.Plan != "starter" && request.Plan != "pro" {
		return nil, fmt.Errorf("invalid plan")
	}
	if len(request.RequestID) < 16 || len(request.RequestID) > 128 {
		return nil, fmt.Errorf("invalid request identifier")
	}
	if !m.planMutation.TryLock() {
		return nil, fmt.Errorf("plan request already in progress")
	}
	defer m.planMutation.Unlock()
	ctx, token, epoch, done, err := m.queryContext(parent)
	if err != nil {
		return nil, err
	}
	defer done()
	endpoint := m.Endpoint()
	id, fallback, err := m.resolveBillingOrganization(ctx, token, endpoint, epoch)
	if err != nil {
		return nil, err
	}
	if fallback != nil {
		return fallback, nil
	}
	method, path := http.MethodPut, "/billing/plan"
	body := map[string]any{"plan": request.Plan}
	if request.UpdateCard {
		delete(body, "plan")
	}
	if request.Checkout {
		method, path = http.MethodPost, "/billing/checkout"
		body["return_url"] = "fennec://billing/checkout/success?request_id=" + url.QueryEscape(request.RequestID)
		body["cancel_url"] = "fennec://billing/checkout/cancel?request_id=" + url.QueryEscape(request.RequestID)
	} else if !request.UpdateCard && request.ExpectedUpgradeEffectiveAt != "" && request.ExpectedUpgradeAmountDueCents != nil {
		body["expected_upgrade_effective_at"] = request.ExpectedUpgradeEffectiveAt
		body["expected_upgrade_amount_due_cents"] = *request.ExpectedUpgradeAmountDueCents
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint+"/v2/organizations/"+url.PathEscape(id)+path, bytes.NewReader(encoded))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", request.RequestID)
	response, err := m.http.Do(req)
	if err != nil {
		return map[string]any{"state": "unknown"}, nil
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusUnauthorized {
		m.RejectCredential(token, epoch)
	}
	var envelope map[string]any
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&envelope); err != nil {
		return map[string]any{"state": "unknown"}, nil
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		failure, _ := envelope["error"].(map[string]any)
		if failure["authorization_reason"] == "required_scope_missing" {
			return map[string]any{"reauth_required": true}, nil
		}
		if response.StatusCode == http.StatusConflict &&
			((!request.Checkout && request.ExpectedUpgradeEffectiveAt != "") || failure["code"] == "plan_upgrade_quote_expired") {
			return map[string]any{"state": "quote_expired", "plan": request.Plan}, nil
		}
		state := "unknown"
		if failure["code"] == "card_declined" {
			state = "declined"
		}
		if failure["code"] == "authentication_required" {
			state = "verification"
		}
		return map[string]any{"state": state}, nil
	}
	result := map[string]any{"state": "waiting", "plan": request.Plan}
	data, _ := envelope["data"].(map[string]any)
	if request.Checkout {
		address, _ := data["url"].(string)
		parsed, err := url.Parse(address)
		if err != nil || parsed.Scheme != "https" || parsed.Host != "checkout.stripe.com" || parsed.User != nil || !strings.HasPrefix(parsed.Path, "/") {
			return nil, fmt.Errorf("invalid payment address")
		}
		result["checkout_url"] = address
	}
	return result, nil
}
