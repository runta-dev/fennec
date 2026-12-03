package linear

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var ErrAuth = errors.New("linear: reconnect in Linear security settings")

type Config struct {
	APIKey string `json:"api_key"`
}

func ConfigPath(home string) string { return filepath.Join(home, ".fen", "linear", "config.json") }

type Client struct {
	key      string
	endpoint string
	http     *http.Client
}

func Load(path string) (*Client, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, ErrAuth
	}
	if err != nil {
		return nil, errors.New("linear: cannot read private credential file")
	}
	var cfg Config
	if json.Unmarshal(data, &cfg) != nil || !strings.HasPrefix(cfg.APIKey, "lin_api_") {
		return nil, ErrAuth
	}
	return &Client{key: cfg.APIKey, endpoint: "https://api.linear.app/graphql", http: &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

func (client *Client) call(ctx context.Context, query string, variables any, target any) error {
	data, err := json.Marshal(map[string]any{"query": query, "variables": variables})
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, client.endpoint, bytes.NewReader(data))
	if err != nil {
		return errors.New("linear: invalid API endpoint")
	}
	request.Header.Set("Authorization", client.key)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("public-file-urls-expire-in", "600")
	response, err := client.http.Do(request)
	if err != nil {
		return errors.New("linear: API request failed; retry next check")
	}
	defer response.Body.Close()
	if response.StatusCode == 401 {
		return ErrAuth
	}
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("linear: API returned HTTP %d", response.StatusCode)
	}
	var payload struct {
		Data   json.RawMessage `json:"data"`
		Errors []struct {
			Extensions struct {
				Code string `json:"code"`
			} `json:"extensions"`
		} `json:"errors"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 16<<20)).Decode(&payload); err != nil {
		return errors.New("linear: invalid API response")
	}
	for _, item := range payload.Errors {
		if item.Extensions.Code == "AUTHENTICATION_ERROR" {
			return ErrAuth
		}
	}
	if len(payload.Errors) > 0 {
		return errors.New("linear: GraphQL request rejected; check permissions and monitor filters")
	}
	if len(payload.Data) == 0 || string(payload.Data) == "null" {
		return errors.New("linear: missing API data")
	}
	if err := json.Unmarshal(payload.Data, target); err != nil {
		return errors.New("linear: invalid API data")
	}
	return nil
}

type Identity struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Organization struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		URLKey string `json:"urlKey"`
	} `json:"organization"`
}

func (client *Client) Viewer(ctx context.Context) (Identity, error) {
	var result struct {
		Viewer Identity `json:"viewer"`
	}
	err := client.call(ctx, `query { viewer { id name organization { id name urlKey } } }`, nil, &result)
	if err == nil && (result.Viewer.ID == "" || result.Viewer.Organization.ID == "") {
		err = ErrAuth
	}
	return result.Viewer, err
}

func (client *Client) Targets(ctx context.Context, output io.Writer) error {
	var result json.RawMessage
	if err := client.call(ctx, `query { teams(first: 100) { nodes { id name key } } projects(first: 100) { nodes { id name } } issueLabels(first: 100) { nodes { id name } } }`, nil, &result); err != nil {
		return err
	}
	return json.NewEncoder(output).Encode(result)
}
