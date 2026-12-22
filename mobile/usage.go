package fennecmobile

import (
	"context"
	"time"

	"fennec/internal/cloudops"
	"fennec/internal/subscriptions"
)

func (s *Sessions) subscriptionOperation(op cloudops.Operation) (string, error) {
	if err := op.Validate(); err != nil {
		return "", err
	}
	timeout := 30 * time.Second
	if op.Kind == "usage_reset" {
		timeout = 60 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	client, _, err := s.connect(ctx)
	if err != nil {
		return "", classify(err)
	}
	transport, err := s.resident(ctx, client)
	if err != nil {
		return "", classify(err)
	}
	raw, err := transport.Operate(ctx, op)
	return string(raw), classify(err)
}

func (s *Sessions) SubscriptionUsage() (string, error) {
	return s.subscriptionOperation(cloudops.Operation{Kind: "usage"})
}

// ResetSubscriptionUsage spends a credit only after the user confirms it in the app.
func (s *Sessions) ResetSubscriptionUsage(account, credit string) (string, error) {
	return s.subscriptionOperation(cloudops.Operation{Kind: "usage_reset", UsageReset: &subscriptions.UsageResetRequest{Provider: "codex", Account: account, Credit: credit, Confirmed: true}})
}
