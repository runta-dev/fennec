package cli

import (
	"context"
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
	Runtime    runta.Runtime `json:"runtime"`
	Shape      runta.Shape   `json:"shape"`
	BoardScope string        `json:"board_scope"`
}

func (c runtaComputer) replacementPath(owner string) string {
	return filepath.Join(c.home, ".config", "fennec", "cloud-replacements", boardNamespace(c.client.Endpoint, owner, "pending")+".json")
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
	if pending.Runtime.Owner != owner || pending.Runtime.ID == "" || !runta.IsFennecRuntime(pending.Runtime) || !boardScopeID.MatchString(pending.BoardScope) {
		return failedComputerReplacement{}, fmt.Errorf("invalid cloud replacement identity")
	}
	return pending, nil
}

func replacementBoardScope(home, endpoint, owner, runtimeID string) string {
	scope := boardNamespace(endpoint, owner, runtimeID)
	var saved string
	data, err := os.ReadFile(filepath.Join(home, ".config", "fennec", "cloud-replacements", scope+".json"))
	if err == nil && json.Unmarshal(data, &saved) == nil && boardScopeID.MatchString(saved) && saved != "local" {
		return saved
	}
	return scope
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
			Runtime:    runta.Runtime{ID: previous.ID, Owner: previous.Owner, Name: previous.Name, Revision: previous.Revision, Environment: map[string]string{"FENNEC_PURPOSE": previous.Environment["FENNEC_PURPOSE"]}},
			Shape:      client.CurrentPlanShape(ctx),
			BoardScope: replacementBoardScope(c.home, client.Endpoint, previous.Owner, previous.ID),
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
	scope := boardNamespace(client.Endpoint, previous.Owner, next.ID)
	if err := writePublicJSON(filepath.Join(c.home, ".config", "fennec", "cloud-replacements", scope+".json"), pending.BoardScope); err != nil {
		return runta.Runtime{}, err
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
