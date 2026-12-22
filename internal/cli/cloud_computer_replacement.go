package cli

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fennec/internal/cloudstate"
	"fennec/internal/cloudtarget"
	"fennec/internal/runta"
	"fmt"
	"os"
	"path/filepath"
)

type failedComputerReplacement struct {
	Runtime runta.Runtime `json:"runtime"`
	Shape   runta.Shape   `json:"shape"`
}

func (c runtaComputer) replacementPath(owner string) string {
	return filepath.Join(c.home, ".config", "fennec", "cloud-replacements", fmt.Sprintf("%x", sha256.Sum256([]byte(c.client.Endpoint+"\x00"+owner+"\x00pending")))+".json")
}

func (c runtaComputer) pendingReplacement(owner string) (failedComputerReplacement, error) {
	var pending failedComputerReplacement
	data, err := os.ReadFile(c.replacementPath(owner))
	if errors.Is(err, os.ErrNotExist) {
		return pending, nil
	}
	if err != nil {
		return pending, err
	}
	if err := json.Unmarshal(data, &pending); err != nil {
		return pending, err
	}
	if pending.Runtime.Owner != owner || pending.Runtime.ID == "" || !runta.IsFennecRuntime(pending.Runtime) {
		return failedComputerReplacement{}, fmt.Errorf("invalid cloud replacement identity")
	}
	return pending, nil
}

func (c runtaComputer) replaceFailedComputer(ctx context.Context, client *runta.Client, previous runta.Runtime, progress func(string, string, string)) (runta.Runtime, error) {
	pending, err := c.pendingReplacement(previous.Owner)
	if err != nil {
		return runta.Runtime{}, err
	}
	if pending.Runtime.ID == "" {
		if previous.Status != "failed" && previous.Status != "error" {
			return runta.Runtime{}, fmt.Errorf("cloud computer has not failed creation")
		}
		pending = failedComputerReplacement{
			Runtime: runta.Runtime{ID: previous.ID, Owner: previous.Owner, Name: previous.Name, Revision: previous.Revision, Environment: map[string]string{"FENNEC_PURPOSE": previous.Environment["FENNEC_PURPOSE"]}},
			Shape:   client.CurrentPlanShape(ctx),
		}
		if err := writePublicJSON(c.replacementPath(previous.Owner), pending); err != nil {
			return runta.Runtime{}, err
		}
	}
	if pending.Runtime.ID != previous.ID {
		return runta.Runtime{}, fmt.Errorf("another cloud replacement is pending")
	}
	if client.SharedAllowed != nil {
		if err := client.SharedAllowed(previous.Owner); err != nil {
			return runta.Runtime{}, err
		}
	}
	if err := client.DeleteFailedOwned(ctx, previous.ID, previous.Owner); err != nil {
		return runta.Runtime{}, fmt.Errorf("delete failed cloud computer: %w", err)
	}
	c.InvalidateSSHCache(previous.ID)
	if runta.LoadSelectedRuntime(c.home, previous.Owner) == previous.ID {
		if err := runta.SaveSelectedRuntime(c.home, previous.Owner, ""); err != nil {
			return runta.Runtime{}, err
		}
	}
	progress("replacing", "", "deleted")
	replacementClient := *client
	replacementClient.CreateShape = pending.Shape
	replacementClient.ResolveCreateShape = nil
	var next runta.Runtime
	if previous.Environment["FENNEC_PURPOSE"] == runta.PurposeIsolated {
		next, err = replacementClient.RecreateIsolated(ctx, previous)
	} else {
		store := cloudstate.NewScoped(c.home, runta.ActiveEnvironment(c.home).Key())
		if err := store.RecordRetiredCreation(previous.Owner, previous.ID); err != nil {
			return runta.Runtime{}, err
		}
		next, err = replacementClient.EnsureShared(ctx)
	}
	if err != nil {
		return runta.Runtime{}, fmt.Errorf("create replacement cloud computer: %w", err)
	}
	if next.ID == previous.ID {
		return runta.Runtime{}, fmt.Errorf("replacement returned the deleted cloud computer")
	}
	if preferences, ok := cloudtarget.ReadTakeoverPreferences(c.TakeoverPreferencesPath(), previous.ID); ok {
		preferences.RuntimeID = next.ID
		if err := writePublicJSON(c.TakeoverPreferencesPath(), preferences); err != nil {
			return runta.Runtime{}, err
		}
	}
	if previous.Environment["FENNEC_PURPOSE"] == runta.PurposeIsolated {
		if err := runta.SaveSelectedRuntime(c.home, next.Owner, next.ID); err != nil {
			return runta.Runtime{}, err
		}
	}
	if err := os.Remove(c.replacementPath(previous.Owner)); err != nil {
		return runta.Runtime{}, err
	}
	return next, nil
}
