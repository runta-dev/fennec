package account

import (
	"context"
	"encoding/json"
	"errors"
	"fennec/internal/launchprofile"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

type httpStatusError struct {
	status     int
	code       string
	authReason string
}

func (e *httpStatusError) Error() string {
	return fmt.Sprintf("account HTTP %d", e.status)
}

func (m *Manager) queryContext(parent context.Context) (context.Context, string, uint64, func(), error) {
	lifecycle, principal, epoch, ok := m.Session()
	if !ok {
		return nil, "", 0, func() {}, fmt.Errorf("login required")
	}
	token, isRunta := principal.RuntaToken()
	if !isRunta {
		return nil, "", 0, func() {}, ErrRuntaAccountRequired
	}
	ctx, cancel := context.WithCancel(parent)
	stop := context.AfterFunc(lifecycle, cancel)
	return ctx, token, epoch, func() { stop(); cancel() }, nil
}
func (m *Manager) get(ctx context.Context, token, address string, epoch uint64) (map[string]any, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	response, err := m.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusUnauthorized {
		m.RejectCredential(token, epoch)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		launchprofile.Record("account.http_status."+strconv.Itoa(response.StatusCode), time.Now(), 0)
		var envelope struct {
			Error struct {
				Code                string `json:"code"`
				AuthorizationReason string `json:"authorization_reason"`
			} `json:"error"`
		}
		_ = json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&envelope)
		return nil, &httpStatusError{
			status:     response.StatusCode,
			code:       envelope.Error.Code,
			authReason: envelope.Error.AuthorizationReason,
		}
	}
	var result map[string]any
	decoder := json.NewDecoder(io.LimitReader(response.Body, 4<<20))
	decoder.UseNumber()
	if err = decoder.Decode(&result); err != nil {
		return nil, err
	}
	return result, nil
}
func (m *Manager) Profile(parent context.Context) (map[string]any, error) {
	ctx, token, epoch, done, err := m.queryContext(parent)
	if err != nil {
		return nil, err
	}
	defer done()
	result, err := m.me(ctx, token, m.Endpoint(), epoch)
	if err != nil {
		return nil, err
	}
	if data, ok := result["data"].(map[string]any); ok {
		result = data
	}
	// Deliberately project public fields instead of forwarding arbitrary API data.
	public := map[string]any{}
	for _, field := range []string{"user_id", "display_name", "email", "account_status", "deletion_requested_at"} {
		if value, ok := result[field].(string); ok && value != "" {
			public[field] = value
		}
	}
	// FEN-447: the sign-in provider's picture; absent when Runta has none.
	if avatar := AvatarURL(result); avatar != "" {
		public["avatar_url"] = avatar
	}
	return public, nil
}

// RefreshProfile clears the cached /v2/me answer and reads the profile again,
// so clients pick up account status changes (such as account_deletion_pending) immediately.
func (m *Manager) RefreshProfile(parent context.Context) (map[string]any, error) {
	m.meMu.Lock()
	m.meCache = meEntry{}
	m.meMu.Unlock()
	return m.Profile(parent)
}
func (m *Manager) Billing(ctx context.Context) (map[string]any, error) {
	return m.billing(ctx, m.Endpoint())
}

func parseMinorUnits(value any) (int64, bool) {
	switch v := value.(type) {
	case json.Number:
		if n, err := v.Int64(); err == nil {
			return n, true
		}
		if f, err := v.Float64(); err == nil {
			return int64(f), true
		}
	case float64:
		return int64(v), true
	case int64:
		return v, true
	case int:
		return int64(v), true
	}
	return 0, false
}

func classifyBillingHTTPFailure(err error) (map[string]any, bool) {
	var statusErr *httpStatusError
	if !errors.As(err, &statusErr) {
		return nil, false
	}
	if statusErr.status == http.StatusForbidden {
		if statusErr.authReason == "required_scope_missing" {
			return map[string]any{"reauth_required": true}, true
		}
		return map[string]any{"web_only": true}, true
	}
	if statusErr.status == http.StatusNotFound {
		return map[string]any{"web_only": true}, true
	}
	return nil, false
}

func (m *Manager) resolveBillingOrganization(ctx context.Context, token, endpoint string, epoch uint64) (string, map[string]any, error) {
	meResp, err := m.me(ctx, token, endpoint, epoch)
	if err == nil {
		me, _ := meResp["data"].(map[string]any)
		if me == nil {
			me = meResp
		}
		role, _ := me["role"].(string)
		if rawScopes, hasScopes := me["scopes"].([]any); hasScopes && len(rawScopes) > 0 {
			hasBillingScope := false
			for _, item := range rawScopes {
				if s, ok := item.(string); ok && s == "billing:read" {
					hasBillingScope = true
					break
				}
			}
			if !hasBillingScope {
				if role == "developer" {
					return "", map[string]any{"web_only": true}, nil
				}
				return "", map[string]any{"reauth_required": true}, nil
			}
		}
		if role == "developer" {
			return "", map[string]any{"web_only": true}, nil
		}
		if orgID, _ := me["organization_id"].(string); strings.TrimSpace(orgID) != "" {
			return strings.TrimSpace(orgID), nil, nil
		}
	} else if fallback, ok := classifyBillingHTTPFailure(err); ok {
		return "", fallback, nil
	}

	organizations, err := m.get(ctx, token, endpoint+"/v2/organizations", epoch)
	if err != nil {
		if fallback, ok := classifyBillingHTTPFailure(err); ok {
			return "", fallback, nil
		}
		return "", nil, err
	}
	rows, ok := organizations["data"].([]any)
	if !ok || len(rows) == 0 {
		launchprofile.Record("billing.organization_count.0", time.Now(), 0)
		return "", nil, fmt.Errorf("one billing organization required")
	}
	for _, item := range rows {
		org, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if org["current"] == true {
			if id, _ := org["id"].(string); id != "" {
				return id, nil, nil
			}
		}
	}
	if len(rows) == 1 {
		if org, ok := rows[0].(map[string]any); ok {
			if id, _ := org["id"].(string); id != "" {
				return id, nil, nil
			}
		}
	}
	launchprofile.Record("billing.organization_count."+strconv.Itoa(len(rows)), time.Now(), 0)
	return "", nil, fmt.Errorf("one billing organization required")
}

func (m *Manager) billing(parent context.Context, apiOrigin string) (map[string]any, error) {
	ctx, token, epoch, done, err := m.queryContext(parent)
	if err != nil {
		return nil, err
	}
	defer done()
	endpoint := strings.TrimRight(strings.TrimSpace(apiOrigin), "/")
	id, fallback, err := m.resolveBillingOrganization(ctx, token, endpoint, epoch)
	if err != nil {
		return nil, err
	}
	if fallback != nil {
		return fallback, nil
	}
	base := endpoint + "/v2/organizations/" + url.PathEscape(id)
	paths := []string{"/billing/account", "/billing/usage?window=30d"}
	results := make([]map[string]any, len(paths))
	errs := make([]error, len(paths))
	var wg sync.WaitGroup
	// The Fennec plan is optional: environments without plans, and older APIs,
	// answer with an error, and the rest of the billing card still shows.
	var plan map[string]any
	wg.Add(1)
	go func() {
		defer wg.Done()
		response, err := m.get(ctx, token, base+"/billing/plan", epoch)
		if err == nil {
			plan, _ = response["data"].(map[string]any)
		}
	}()
	for i, path := range paths {
		wg.Add(1)
		go func(i int, path string) {
			defer wg.Done()
			response, err := m.get(ctx, token, base+path, epoch)
			if err != nil {
				errs[i] = err
				return
			}
			var valid bool
			results[i], valid = response["data"].(map[string]any)
			if !valid {
				errs[i] = fmt.Errorf("invalid billing response")
			}
		}(i, path)
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			if fallback, ok := classifyBillingHTTPFailure(err); ok {
				return fallback, nil
			}
			return nil, err
		}
	}
	account, usage := results[0], results[1]
	balance, _ := account["credit_balance"].(map[string]any)
	currency, _ := account["currency"].(string)
	if currency == "" {
		currency = "USD"
	}
	result := map[string]any{"currency": currency, "stale": balance["freshness"] == "stale" || usage["freshness"] == "stale"}
	if accessState, _ := account["access_state"].(string); accessState != "" {
		result["access_state"] = accessState
	}
	if reason, _ := account["restriction_reason"].(string); reason != "" {
		result["restriction_reason"] = reason
	}
	if balance["freshness"] != "unavailable" {
		if amount, ok := parseMinorUnits(balance["amount_minor"]); ok {
			result["balance"] = amount
		}
	}
	if usage["freshness"] != "unavailable" {
		if breakdown, ok := usage["breakdown"].([]any); ok {
			var total int64
			for _, row := range breakdown {
				if item, ok := row.(map[string]any); ok {
					if amount, ok := parseMinorUnits(item["amount_minor"]); ok {
						total += amount
					}
				}
			}
			result["spend"] = total
		}
		quantities, _ := usage["quantities"].([]any)
		for _, measure := range []struct{ field, metric, unit string }{{"cpu", "vcpu_hours", "vCPU-h"}, {"memory", "memory_gib_hours", "GiB-h"}, {"disk", "disk_gib_hours", "GiB-h"}} {
			total, covered := float64(0), float64(0)
			for _, row := range quantities {
				item, ok := row.(map[string]any)
				if !ok {
					continue
				}
				metric, _ := item["metric"].(string)
				if metric != measure.metric && metric != "runta_"+measure.metric {
					continue
				}
				text, _ := item["quantity_decimal"].(string)
				quantity, err := strconv.ParseFloat(text, 64)
				if err != nil {
					continue
				}
				total += quantity
				// The part the Fennec plan covers costs nothing; spend above already
				// leaves it out. Older APIs omit the field.
				text, _ = item["covered_quantity_decimal"].(string)
				if part, err := strconv.ParseFloat(text, 64); err == nil {
					covered += part
				}
			}
			// When freshness is fresh or stale, an omitted metric row represents 0.00
			// billable usage rather than missing data. Only freshness=="unavailable"
			// leaves the field unset.
			result[measure.field] = fmt.Sprintf("%.2f %s", total, measure.unit)
			// <field>_included: the plan-covered hours, and <field>_fully_included
			// when the plan covers all of them, so the card can mark them Included.
			if covered > 0 {
				result[measure.field+"_included"] = fmt.Sprintf("%.2f %s", min(covered, total), measure.unit)
				result[measure.field+"_fully_included"] = covered >= total
			}
		}
	}
	addPlan(result, plan)
	addBillingNotice(result, account, usage, time.Now())
	result["billing_identity"] = endpoint + "/" + id
	m.mu.Lock()
	if stage, _ := result["billing_notice"].(string); m.noticeDismissals[endpoint+"/"+id][stage] {
		result["billing_notice_dismissed"] = true
	}
	m.mu.Unlock()
	return result, nil
}

// addPlan copies the Fennec plan into the billing result: plan ("starter",
// "pro" or "" without a plan), plan_next, plan_cancel_at_period_end,
// plan_period_end (RFC 3339), plan_allowances and optional plan_upgrade_preview.
func addPlan(result, plan map[string]any) {
	if plan == nil {
		return
	}
	name, _ := plan["plan"].(string)
	result["plan"] = name
	if attempt, ok := plan["last_change"].(map[string]any); ok {
		public := map[string]any{}
		for _, key := range []string{"plan", "status", "reason", "updated_at"} {
			if value, ok := attempt[key].(string); ok {
				public[key] = value
			}
		}
		result["plan_last_change"] = public
	}
	if next, _ := plan["next_plan"].(string); next != "" {
		result["plan_next"] = next
	}
	if cancel, ok := plan["cancel_at_period_end"].(bool); ok {
		result["plan_cancel_at_period_end"] = cancel
	}
	if end, _ := plan["period_end"].(string); end != "" {
		result["plan_period_end"] = end
	}
	if preview, ok := plan["upgrade_preview"].(map[string]any); ok {
		target, _ := preview["plan"].(string)
		effectiveAt, _ := preview["effective_at"].(string)
		newPeriodEnd, _ := preview["new_period_end"].(string)
		fullPriceCents, okFull := parseMinorUnits(preview["full_price_cents"])
		creditCents, okCredit := parseMinorUnits(preview["credit_cents"])
		amountDueCents, okDue := parseMinorUnits(preview["amount_due_cents"])
		if target != "" && effectiveAt != "" && okFull && okCredit && okDue {
			public := map[string]any{
				"plan":             target,
				"effective_at":     effectiveAt,
				"full_price_cents": fullPriceCents,
				"credit_cents":     creditCents,
				"amount_due_cents": amountDueCents,
			}
			if newPeriodEnd != "" {
				public["new_period_end"] = newPeriodEnd
			}
			result["plan_upgrade_preview"] = public
		}
	}
	allowances := []map[string]any{}
	rows, _ := plan["allowances"].([]any)
	for _, row := range rows {
		item, ok := row.(map[string]any)
		if !ok {
			continue
		}
		resource, _ := item["resource"].(string)
		unit, _ := item["unit"].(string)
		included, _ := item["included_quantity_decimal"].(string)
		remaining, _ := item["remaining_quantity_decimal"].(string)
		if resource == "" || included == "" || remaining == "" {
			continue
		}
		allowances = append(allowances, map[string]any{
			"resource": resource, "unit": unit, "included": included, "remaining": remaining,
		})
	}
	result["plan_allowances"] = allowances
}

// meFresh is how long the signed-in identity is reused. Opening the popup asks
// for the profile and the account tab for billing; both need /v2/me, and the
// billing request could only start after it, adding an API round trip.
const meFresh = 5 * time.Minute

type meEntry struct {
	endpoint string
	epoch    uint64
	at       time.Time
	data     map[string]any
}

// me returns /v2/me for this credential, reusing a recent answer. Callers only
// read the result. Failures are never stored, so a rejected credential is
// noticed on the next request.
func (m *Manager) me(ctx context.Context, token, endpoint string, epoch uint64) (map[string]any, error) {
	m.meMu.Lock()
	cached := m.meCache
	m.meMu.Unlock()
	if cached.data != nil && cached.endpoint == endpoint && cached.epoch == epoch && time.Since(cached.at) < meFresh {
		return cached.data, nil
	}
	result, err := m.get(ctx, token, endpoint+"/v2/me", epoch)
	if err != nil {
		return nil, err
	}
	m.meMu.Lock()
	m.meCache = meEntry{endpoint: endpoint, epoch: epoch, at: time.Now(), data: result}
	m.meMu.Unlock()
	return result, nil
}

// Organization is one of the signed-in user's Runta organizations.
type Organization struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Current bool   `json:"current"`
}

// Organizations lists the user's Runta organizations, for the desktop
// window's organization switcher.
func (m *Manager) Organizations(parent context.Context) ([]Organization, error) {
	ctx, token, epoch, done, err := m.queryContext(parent)
	if err != nil {
		return nil, err
	}
	defer done()
	response, err := m.get(ctx, token, strings.TrimRight(strings.TrimSpace(m.Endpoint()), "/")+"/v2/organizations", epoch)
	if err != nil {
		return nil, err
	}
	rows, _ := response["data"].([]any)
	organizations := []Organization{}
	for _, item := range rows {
		row, ok := item.(map[string]any)
		if !ok {
			continue
		}
		id, _ := row["id"].(string)
		name, _ := row["name"].(string)
		if strings.TrimSpace(id) == "" {
			continue
		}
		if strings.TrimSpace(name) == "" {
			name, _ = row["slug"].(string)
		}
		organizations = append(organizations, Organization{ID: id, Name: name, Current: row["current"] == true})
	}
	return organizations, nil
}
