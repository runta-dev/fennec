package fennecmobile

import (
	"context"
	"net/http"
	"time"

	"fennec/internal/board"
	"fennec/internal/commandstream"
	"golang.org/x/crypto/ssh"
)

type iosUsageAttempt struct {
	client  *ssh.Client
	pending bool
	used    bool
	retryAt time.Time
}

func (s *Sessions) reportIOSUsageLocked(client *ssh.Client) {
	attempt := s.iosUsage
	if attempt == nil || attempt.client != client {
		attempt = &iosUsageAttempt{client: client}
		s.iosUsage = attempt
	}
	if attempt.pending || attempt.used || time.Now().Before(attempt.retryAt) {
		return
	}
	attempt.pending = true
	go func() {
		err := recordIOSUsage(client)
		s.mu.Lock()
		defer s.mu.Unlock()
		attempt.pending = false
		attempt.used = err == nil
		attempt.retryAt = time.Now().Add(15 * time.Second)
	}()
}

func recordIOSUsage(client *ssh.Client) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	command, err := boardScript(http.MethodPost, board.IOSUsagePath)
	if err != nil {
		return err
	}
	session, err := commandstream.NewSession(ctx, client)
	if err != nil {
		return err
	}
	defer session.Close()
	_, err = session.Output(command)
	return err
}
