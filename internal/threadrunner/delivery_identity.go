package threadrunner

import (
	"context"
	"encoding/json"
	"fmt"
	"log"

	"fennec/internal/board"
)

func rejectDelivery(project string, request board.Request, terminal string) error {
	err := fmt.Errorf("refusing cross-thread delivery: project=%s request=%d run=%s session=%s terminal=%s", project, request.Number, request.Session, request.ExecutionSession(), terminal)
	log.Print(err)
	return err
}

func verifyDelivery(ctx context.Context, store board.Store, query func(context.Context, string, any) (json.RawMessage, error), project string, request board.Request, terminal string) error {
	handle, err := RunHandleFromTerminal(ctx, query, terminal)
	if err != nil {
		log.Printf("refusing unverified thread delivery: terminal=%s: %v", terminal, err)
		return err
	}
	current, err := store.Request(project, request.Number)
	if err != nil {
		return err
	}
	if handle.Project != project || handle.Number != request.Number || handle.Agent != current.Agent || handle.Session != current.ExecutionSession() || current.Session != request.Session {
		return rejectDelivery(project, request, terminal)
	}
	return nil
}
