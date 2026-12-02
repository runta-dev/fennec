package formvault

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"
)

type Input struct {
	Sealed    string `json:"sealed,omitempty"`
	Target    Target `json:"target,omitempty"`
	Reference string `json:"reference"`
	Grant     Grant  `json:"grant"`
	Scope     Scope  `json:"scope"`
}

func (vault *Vault) Handler(ingestionToken string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /store", func(writer http.ResponseWriter, request *http.Request) {
		if len(ingestionToken) < 32 || subtle.ConstantTimeCompare([]byte(request.Header.Get("Authorization")), []byte("Bearer "+ingestionToken)) != 1 {
			http.Error(writer, "unauthorized", http.StatusUnauthorized)
			return
		}
		request.Body = http.MaxBytesReader(writer, request.Body, 64<<10)
		var input Input
		if json.NewDecoder(request.Body).Decode(&input) != nil {
			http.Error(writer, "invalid secure operation", 400)
			return
		}
		opened, err := vault.openSealed(input.Sealed)
		if err != nil {
			http.Error(writer, "invalid sealed input", 400)
			return
		}
		defer clear(opened.Grant.Secret)
		expectedTarget, _ := json.Marshal(input.Target)
		sealedTarget, _ := json.Marshal(opened.Grant.Target)
		if opened.Reference != input.Reference || opened.Grant.Scope != input.Scope || !bytes.Equal(expectedTarget, sealedTarget) {
			http.Error(writer, "invalid sealed scope", 400)
			return
		}
		if err := vault.Store(request.Context(), opened.Reference, opened.Grant); err != nil {
			http.Error(writer, "secure operation unavailable", 409)
			return
		}
		writer.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /use", func(writer http.ResponseWriter, request *http.Request) {
		request.Body = http.MaxBytesReader(writer, request.Body, 4096)
		var input Input
		if json.NewDecoder(request.Body).Decode(&input) != nil {
			http.Error(writer, "invalid secure operation", 400)
			return
		}
		status, err := vault.Use(request.Context(), input.Reference, input.Scope)
		if err != nil {
			http.Error(writer, "secure reference unavailable", 409)
			return
		}
		writer.Header().Set("Content-Type", "application/json")
		json.NewEncoder(writer).Encode(map[string]int{"status": status})
	})
	return mux
}

type Client struct {
	URL            string
	IngestionToken string
	HTTP           *http.Client
}

func (client Client) call(ctx context.Context, path string, input Input) (int, error) {
	if !strings.HasPrefix(client.URL, "https://") {
		return 0, ErrUnavailable
	}
	encoded, err := json.Marshal(input)
	if err != nil {
		return 0, ErrInvalid
	}
	defer clear(encoded)
	request, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(client.URL, "/")+path, bytes.NewReader(encoded))
	if err != nil {
		return 0, ErrUnavailable
	}
	request.Header.Set("Content-Type", "application/json")
	if path == "/store" {
		request.Header.Set("Authorization", "Bearer "+client.IngestionToken)
	}
	transport := client.HTTP
	if transport == nil {
		transport = &http.Client{Timeout: 35 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	response, err := transport.Do(request)
	if err != nil {
		return 0, ErrUnavailable
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNoContent {
		return 0, nil
	}
	if response.StatusCode != http.StatusOK {
		return 0, ErrUnavailable
	}
	var result struct {
		Status int `json:"status"`
	}
	if json.NewDecoder(io.LimitReader(response.Body, 4096)).Decode(&result) != nil {
		return 0, ErrUnavailable
	}
	return result.Status, nil
}

func (client Client) StoreSealed(ctx context.Context, reference, sealed string, scope Scope, target Target) error {
	_, err := client.call(ctx, "/store", Input{Reference: reference, Sealed: sealed, Scope: scope, Target: target})
	return err
}

func (client Client) Use(ctx context.Context, reference string, scope Scope) (int, error) {
	return client.call(ctx, "/use", Input{Reference: reference, Scope: scope})
}
