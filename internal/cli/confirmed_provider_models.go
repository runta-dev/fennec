package cli

import (
	"encoding/json"
	"errors"
	"fennec/internal/setup"
	"time"
)

var errConfirmedModelsUnavailable = errors.New("confirmed providers offer no models")

// magpieProviders is what the model wait reads of cloud Magpie's
// /api/providers answer.
type magpieProviders struct {
	Last      bool   `json:"last"`
	Fetching  bool   `json:"fetching"`
	FileError string `json:"fileError"`
	Providers []struct {
		ID        string     `json:"id"`
		Off       bool       `json:"off"`
		NoModels  bool       `json:"noModels"`
		Fetched   *time.Time `json:"fetched"`
		ListError string     `json:"listError"`
		Models    []struct {
			On bool `json:"on"`
		} `json:"models"`
	} `json:"providers"`
	Excluded []struct {
		Agent     string `json:"agent"`
		SignedOut bool   `json:"signedOut"`
		Retry     bool   `json:"retry"`
	} `json:"excluded"`
}

// Only a fresh provider response with explicit negative evidence can stop the
// wait. Missing rows, failed reads and lists still being fetched are unknown.
// In particular, signedOut + retry means a credential read is pending/failed,
// not that the user has no sign-in. Never interpret human-readable reasons.
func confirmedProvidersUnavailable(raw json.RawMessage, providers []string, since time.Time) bool {
	var state magpieProviders
	if json.Unmarshal(raw, &state) != nil || state.Last || state.Fetching || state.FileError != "" || state.Providers == nil || len(providers) == 0 {
		return false
	}
	for _, allowed := range providers {
		known, unavailable := false, true
		for _, p := range state.Providers {
			if setup.CanonicalCredentialProvider(p.ID) != allowed {
				continue
			}
			known = true
			empty := p.Fetched != nil && !p.Fetched.Before(since) && p.ListError == "" && p.Models != nil && len(p.Models) == 0
			unavailable = unavailable && (p.Off || p.NoModels || empty)
		}
		// A present provider takes precedence over an excluded account from the
		// same family: another account may still offer models.
		if !known {
			for _, excluded := range state.Excluded {
				if setup.CanonicalCredentialProvider(excluded.Agent) == allowed && excluded.SignedOut && !excluded.Retry {
					known = true
				}
			}
		}
		if !known || !unavailable {
			return false
		}
	}
	return true
}
