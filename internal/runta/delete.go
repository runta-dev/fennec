package runta

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

var ErrDeletionAccountChanged = errors.New("account changed; sign in to the confirmed account again")
var ErrDeletionRejected = errors.New("cloud computer changed; review a new deletion preview")

// DeleteOwnedShared removes only the exact shared runtime approved in a fresh preview.
// A successful DELETE response is acceptance, not proof of deletion. Never
// retry a destructive request with a new revision or resolve a replacement ID.
func (c *Client) DeleteOwnedShared(ctx context.Context, id, owner string, revision uint64) error {
	return c.deleteOwned(ctx, id, owner, revision, func(r Runtime) bool {
		return r.Environment["FENNEC_PURPOSE"] == PurposeShared
	})
}

// DeleteOwned removes an owned Fennec cloud computer (shared or isolated) matching
// the exact revision and waits until deletion is confirmed.
func (c *Client) DeleteOwned(ctx context.Context, id, owner string, revision uint64) error {
	return c.deleteOwned(ctx, id, owner, revision, IsFennecRuntime)
}

func (c *Client) DeleteFailedOwned(ctx context.Context, id, owner string) error {
	runtime, err := c.Get(ctx, id)
	if isRuntimeMissing(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return c.deleteOwned(ctx, id, owner, runtime.Revision, func(current Runtime) bool {
		if !IsFennecRuntime(current) {
			return false
		}
		if current.Status == "deleting" || current.Status == "deleted" {
			return true
		}
		return (current.Status == "failed" || current.Status == "error") && (current.Resources == nil || current.Resources.Current.ObservedDiskGiB == 0)
	})
}

func (c *Client) DeleteOwnedIsolated(ctx context.Context, id, owner string, revision uint64, name string) error {
	return c.deleteOwned(ctx, id, owner, revision, func(runtime Runtime) bool {
		return name != "" && runtime.Name == name && runtime.Environment["FENNEC_PURPOSE"] == PurposeIsolated
	})
}

func (c *Client) deleteOwned(ctx context.Context, id, owner string, revision uint64, allow func(Runtime) bool) error {
	if id == "" || owner == "" {
		return fmt.Errorf("confirmed runtime identity required")
	}
	user, err := c.CurrentUser(ctx)
	if err != nil {
		return err
	}
	if user != owner {
		return ErrDeletionAccountChanged
	}
	runtime, err := c.Get(ctx, id)
	if isRuntimeMissing(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if runtime.Owner != owner || !allow(runtime) {
		return fmt.Errorf("runtime ownership or Fennec identity changed")
	}
	if runtime.Status == "deleted" {
		return nil
	}
	if runtime.Revision != revision && runtime.Status != "deleting" {
		return ErrDeletionRejected
	}
	var deletionErr error
	if runtime.Status != "deleting" {
		deletionErr = c.request(ctx, http.MethodDelete, fmt.Sprintf("/v2/runtimes/%s?expected_revision=%d", url.PathEscape(id), revision), nil, "", nil)
		var rejected *APIError
		if errors.As(deletionErr, &rejected) && rejected.Status >= 400 && rejected.Status < 500 && rejected.Status != http.StatusNotFound {
			if rejected.Status == http.StatusConflict || rejected.Status == http.StatusPreconditionFailed {
				return errors.Join(ErrDeletionRejected, deletionErr)
			}
			return deletionErr
		}
		// Even a lost response may have committed. Read the same ID before deciding;
		// never replay DELETE or treat an authorization failure as proof of absence.
	}
	interval := c.PollInterval
	if interval == 0 {
		interval = time.Second
	}
	for {
		current, err := c.Get(ctx, id)
		if isRuntimeMissing(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("cloud deletion is not confirmed: %w", err)
		}
		if current.Owner != owner || !allow(current) {
			return fmt.Errorf("cloud identity changed while verifying deletion")
		}
		if current.Status == "deleted" {
			return nil
		}
		if deletionErr != nil && current.Status != "deleting" {
			return fmt.Errorf("cloud deletion is not confirmed: %w", deletionErr)
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return fmt.Errorf("cloud deletion is not confirmed: %w", ctx.Err())
		case <-timer.C:
		}
	}
}
func isRuntimeMissing(err error) bool {
	var api *APIError
	return errors.As(err, &api) && api.Status == http.StatusNotFound
}
