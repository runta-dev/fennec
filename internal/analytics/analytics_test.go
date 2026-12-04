package analytics

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateReadOnlySQL(t *testing.T) {
	valid := []struct {
		in   string
		want string
	}{
		{"SELECT COUNT() FROM fennec_telemetry", "SELECT COUNT() FROM fennec_telemetry FORMAT JSON"},
		{"  SELECT 1;  ", "SELECT 1 FORMAT JSON"},
		{"WITH cte AS (SELECT 1) SELECT * FROM cte FORMAT JSON", "WITH cte AS (SELECT 1) SELECT * FROM cte FORMAT JSON"},
	}
	for _, tc := range valid {
		got, err := ValidateReadOnlySQL(tc.in)
		if err != nil || got != tc.want {
			t.Fatalf("ValidateReadOnlySQL(%q) = (%q, %v), want (%q, nil)", tc.in, got, err, tc.want)
		}
	}

	invalid := []string{
		"",
		"DELETE FROM fennec_telemetry",
		"DROP TABLE fennec_telemetry",
		"INSERT INTO fennec_telemetry VALUES (1)",
		"SELECT 1; SELECT 2",
	}
	for _, q := range invalid {
		if _, err := ValidateReadOnlySQL(q); err == nil {
			t.Fatalf("expected error for %q", q)
		}
	}
}

func TestClientStatusEventsUsersAndSQL(t *testing.T) {
	var queries []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-ro-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		body, _ := io.ReadAll(r.Body)
		q := string(body)
		queries = append(queries, q)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(q, "MIN(timestamp)") && strings.Contains(q, "COUNT(DISTINCT blob7)"):
			_, _ = w.Write([]byte(`{"meta":[],"data":[{"events":"120","distinct_installs":"12","first_ts":"2026-12-03 13:00:00","last_ts":"2026-12-04 08:00:00"}],"rows":1}`))
		case strings.Contains(q, "GROUP BY client, os, channel") && strings.Contains(q, "distinct_installs"):
			_, _ = w.Write([]byte(`{"meta":[],"data":[{"client":"menubar","os":"darwin","channel":"dev","distinct_installs":"8","events":"100"}],"rows":1}`))
		case strings.Contains(q, "GROUP BY client, os, channel") && strings.Contains(q, "distinct_users"):
			_, _ = w.Write([]byte(`{"meta":[],"data":[{"client":"menubar","os":"darwin","channel":"dev","distinct_users":"3"}],"rows":1}`))
		case strings.Contains(q, "COUNT(DISTINCT blob16) AS distinct_users FROM"):
			_, _ = w.Write([]byte(`{"meta":[],"data":[{"distinct_users":"4"}],"rows":1}`))
		case strings.Contains(q, "GROUP BY event, client, os, channel"):
			_, _ = w.Write([]byte(`{"meta":[],"data":[{"event":"app_started","client":"menubar","os":"darwin","channel":"dev","rows":"10","events":"10"}],"rows":1}`))
		case strings.Contains(q, "MIN(timestamp)"):
			_, _ = w.Write([]byte(`{"meta":[],"data":[{"rows":"120","events":"120","first_ts":"2026-12-03 13:00:00","last_ts":"2026-12-04 08:00:00"}],"rows":1}`))
		default:
			_, _ = w.Write([]byte(`{"meta":[{"name":"rows","type":"UInt64"}],"data":[{"rows":"5"}],"rows":1}`))
		}
	}))
	defer server.Close()

	cfg := Config{
		AccountID:   "acct123",
		APIToken:    "test-ro-token",
		Dataset:     "fennec_telemetry",
		TestDataset: "fennec_telemetry_test",
		APIBase:     server.URL,
	}
	client, err := NewClient(cfg)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	status, err := client.Status(context.Background())
	if err != nil || !status.Connected || status.Dataset != "fennec_telemetry" || status.IntegrationDataset != "fennec_telemetry_integration" {
		t.Fatalf("Status: %+v, %v", status, err)
	}

	events, err := client.Events(context.Background(), QueryOptions{Env: "prod", Days: 7, Platform: "darwin"})
	if err != nil || events.TotalEvents != 120 || events.Dataset != "fennec_telemetry" || len(events.Breakdown) != 1 {
		t.Fatalf("Events: %+v, %v", events, err)
	}

	users, err := client.Users(context.Background(), QueryOptions{Env: "integration", Days: 7})
	if err != nil || users.Dataset != "fennec_telemetry_integration" || users.Note != "" || users.DistinctInstalls != 12 || users.DistinctUsers != 4 || len(users.Breakdown) != 1 || users.Breakdown[0].DistinctUsers != 3 {
		t.Fatalf("Users(integration): %+v, %v", users, err)
	}
	foundIntegrationQuery := false
	for _, q := range queries {
		if strings.Contains(q, "FROM fennec_telemetry_integration") {
			foundIntegrationQuery = true
			break
		}
	}
	if !foundIntegrationQuery {
		t.Fatalf("expected query against fennec_telemetry_integration, got %v", queries)
	}

	allUsers, err := client.Users(context.Background(), QueryOptions{Env: "all", Days: 7})
	if err != nil || allUsers.Env != "all" || allUsers.DistinctInstalls != 24 || allUsers.DistinctUsers != 8 || len(allUsers.Breakdown) != 2 {
		t.Fatalf("Users(all): %+v, %v", allUsers, err)
	}

	sqlRes, err := client.SQLForEnv(context.Background(), "integration", "SELECT COUNT() AS rows FROM {{dataset}}")
	if err != nil || sqlRes.Rows != 1 {
		t.Fatalf("SQLForEnv: %+v, %v", sqlRes, err)
	}
	if last := queries[len(queries)-1]; !strings.Contains(last, "FROM fennec_telemetry_integration") {
		t.Fatalf("SQLForEnv did not substitute dataset: %s", last)
	}
}

func TestCommandConfigureAndStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"meta":[],"data":[{"rows":"1"}],"rows":1}`))
	}))
	defer server.Close()

	home := t.TempDir()
	cfgPath := filepath.Join(home, ".fen", "analytics", "config.json")
	var out bytes.Buffer
	err := Command(
		context.Background(),
		home,
		[]string{"configure", "--config", cfgPath, "--account-id", "acct123", "--api-base", server.URL},
		strings.NewReader("secret-ro-token\n"),
		&out,
	)
	if err != nil {
		t.Fatalf("configure: %v", err)
	}
	if strings.Contains(out.String(), "secret-ro-token") {
		t.Fatalf("token leaked to stdout: %s", out.String())
	}
	var saved map[string]any
	if err := json.Unmarshal(out.Bytes(), &saved); err != nil || saved["saved"] != true {
		t.Fatalf("unexpected configure output: %s", out.String())
	}
}
