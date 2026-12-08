package account

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPlanCheckoutTrustAndIdempotency(t *testing.T) {
	for _, address := range []string{"https://checkout.stripe.com/c/pay/test", "https://checkout.stripe.com.evil.example/pay", "http://checkout.stripe.com/pay", "https://user@checkout.stripe.com/pay"} {
		t.Run(address, func(t *testing.T) {
			writes := 0
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				if request.Header.Get("Authorization") != "Bearer private" {
					t.Error("missing credential")
				}
				if request.URL.Path == "/v2/me" {
					json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"organization_id": "org", "role": "owner", "scopes": []string{"billing:read", "billing:plan"}}})
					return
				}
				writes++
				if request.Method != "POST" || request.URL.Path != "/v2/organizations/org/billing/checkout" {
					t.Errorf("unexpected request: %s %s", request.Method, request.URL.Path)
				}
				if request.Header.Get("Idempotency-Key") != "fen1156-request-key" {
					t.Error("missing idempotency key")
				}
				var body map[string]string
				json.NewDecoder(request.Body).Decode(&body)
				if body["plan"] != "starter" || body["cancel_url"] != "fennec://billing/checkout/cancel?request_id=fen1156-request-key" || body["return_url"] != "fennec://billing/checkout/success?request_id=fen1156-request-key" {
					t.Errorf("unexpected checkout body: %v", body)
				}
				json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"url": address, "secret": "must-not-leak"}})
			}))
			defer server.Close()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			manager := New(ctx, &memoryCredentials{token: "private"}, server.URL)
			if err := manager.Restore(ctx); err != nil {
				t.Fatal(err)
			}
			result, err := manager.PurchasePlan(ctx, PlanPurchase{Plan: "starter", Checkout: true, RequestID: "fen1156-request-key"})
			trusted := address == "https://checkout.stripe.com/c/pay/test"
			if trusted != (err == nil) {
				t.Fatalf("trusted=%v result=%v error=%v", trusted, result, err)
			}
			if result["secret"] != nil || writes != 1 {
				t.Fatalf("unsafe projection or repeated write: %v writes=%d", result, writes)
			}
		})
	}
}

func TestPlanUncertainWriteIsNotRetried(t *testing.T) {
	writes := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/v2/me" {
			json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"organization_id": "org", "scopes": []string{"billing:read"}}})
			return
		}
		writes++
		writer.WriteHeader(http.StatusServiceUnavailable)
		writer.Write([]byte(`{"error":{"code":"unavailable"}}`))
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	manager := New(ctx, &memoryCredentials{token: "private"}, server.URL)
	if err := manager.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	result, err := manager.PurchasePlan(ctx, PlanPurchase{Plan: "pro", RequestID: "fen1156-request-key"})
	if err != nil || result["state"] != "unknown" || writes != 1 {
		t.Fatalf("result=%v error=%v writes=%d", result, err, writes)
	}
}

func TestPaymentMethodUpdateDoesNotChangePlan(t *testing.T) {
	writes := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/v2/me" {
			json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"organization_id": "org", "scopes": []string{"billing:read", "billing:plan"}}})
			return
		}
		writes++
		if request.Method != http.MethodPost || request.URL.Path != "/v2/organizations/org/billing/checkout" {
			t.Errorf("unexpected payment method request: %s %s", request.Method, request.URL.Path)
		}
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Error(err)
			writer.WriteHeader(http.StatusBadRequest)
			return
		}
		if _, exists := body["plan"]; exists {
			t.Error("updating the card must not request a plan change")
		}
		json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"url": "https://checkout.stripe.com/c/pay/setup"}})
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	manager := New(ctx, &memoryCredentials{token: "private"}, server.URL)
	if err := manager.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	_, err := manager.PurchasePlan(ctx, PlanPurchase{Checkout: true, UpdateCard: true, RequestID: "fen1156-card-update"})
	if err != nil || writes != 1 {
		t.Fatalf("error=%v writes=%d", err, writes)
	}
	_, err = manager.PurchasePlan(ctx, PlanPurchase{Plan: "pro", Checkout: true, UpdateCard: true, RequestID: "fen1156-invalid-card-update"})
	if err == nil || writes != 1 {
		t.Fatalf("conflicting card update accepted: error=%v writes=%d", err, writes)
	}
}

func TestUpgradePreviewProjectionAndQuoteConfirmation(t *testing.T) {
	status := http.StatusOK
	var receivedBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/v2/me":
			json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"organization_id": "org", "role": "owner", "scopes": []string{"billing:read", "billing:plan"}}})
		case "/v2/organizations/org/billing/account":
			json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"currency": "USD", "access_state": "active", "credit_balance": map[string]any{"amount_minor": 0, "freshness": "fresh"}}})
		case "/v2/organizations/org/billing/usage":
			json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"freshness": "fresh", "breakdown": []any{}, "quantities": []any{}}})
		case "/v2/organizations/org/billing/plan":
			if request.Method == http.MethodGet {
				json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{
					"plan":                 "starter",
					"period_end":           "2026-12-28T12:00:00Z",
					"cancel_at_period_end": false,
					"allowances":           []any{},
					"upgrade_preview": map[string]any{
						"plan":             "pro",
						"effective_at":     "2026-11-28T13:00:00Z",
						"new_period_end":   "2026-12-28T13:00:00Z",
						"full_price_cents": 5000,
						"credit_cents":     2290,
						"amount_due_cents": 2710,
					},
				}})
				return
			}
			receivedBody = nil
			if err := json.NewDecoder(request.Body).Decode(&receivedBody); err != nil {
				t.Error(err)
			}
			writer.WriteHeader(status)
			if status == http.StatusConflict {
				writer.Write([]byte(`{"error":{"code":"failed_precondition","message":"Upgrade price changed at the hour boundary."}}`))
				return
			}
			json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"plan": "pro"}})
		default:
			writer.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	manager := New(ctx, &memoryCredentials{token: "private"}, server.URL)
	if err := manager.Restore(ctx); err != nil {
		t.Fatal(err)
	}

	billing, err := manager.Billing(ctx)
	if err != nil {
		t.Fatal(err)
	}
	preview, ok := billing["plan_upgrade_preview"].(map[string]any)
	if !ok || preview["plan"] != "pro" || preview["effective_at"] != "2026-11-28T13:00:00Z" ||
		preview["full_price_cents"] != int64(5000) || preview["credit_cents"] != int64(2290) || preview["amount_due_cents"] != int64(2710) {
		t.Fatalf("unexpected upgrade preview: %+v", billing["plan_upgrade_preview"])
	}

	due := int64(2710)
	result, err := manager.PurchasePlan(ctx, PlanPurchase{
		Plan:                          "pro",
		RequestID:                     "fen1245-upgrade-confirm",
		ExpectedUpgradeEffectiveAt:    "2026-11-28T13:00:00Z",
		ExpectedUpgradeAmountDueCents: &due,
	})
	if err != nil || result["state"] != "waiting" {
		t.Fatalf("unexpected upgrade result: result=%+v err=%v", result, err)
	}
	if receivedBody["expected_upgrade_effective_at"] != "2026-11-28T13:00:00Z" || receivedBody["expected_upgrade_amount_due_cents"] != float64(2710) {
		t.Fatalf("unexpected upgrade request body: %+v", receivedBody)
	}

	status = http.StatusConflict
	result, err = manager.PurchasePlan(ctx, PlanPurchase{
		Plan:                          "pro",
		RequestID:                     "fen1245-upgrade-expired",
		ExpectedUpgradeEffectiveAt:    "2026-11-28T13:00:00Z",
		ExpectedUpgradeAmountDueCents: &due,
	})
	if err != nil || result["state"] != "quote_expired" || result["plan"] != "pro" {
		t.Fatalf("expected quote_expired on 409: result=%+v err=%v", result, err)
	}
}
