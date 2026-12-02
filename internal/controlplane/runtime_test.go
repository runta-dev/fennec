package controlplane

import (
	"context"
	"encoding/json"
	"fennec/internal/account"
	"fennec/internal/byoc"
	"fennec/internal/cloudstate"
	"fennec/internal/connectivity"
	"fennec/internal/control"
	"fennec/internal/runta"
	"fmt"

	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh/knownhosts"
)

func TestPreparationRetriesConnectionLossWhileRoutingStaysOnline(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	manager := account.New(ctx, &testCredentials{token: "fixture"}, "")
	if err := manager.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int64
	controller := &Controller{
		Account: manager, Connectivity: connectivity.NewMonitor(func() bool { return true }, time.Hour),
		Prepare: func(context.Context, account.Principal, io.Writer) error {
			if calls.Add(1) == 1 {
				return fmt.Errorf("shared SSH lost during readiness check: %w", io.EOF)
			}
			return nil
		},
	}
	controller.Start(ctx)
	for controller.runtimeSnapshot().Stage != "ready" {
		select {
		case <-ctx.Done():
			t.Fatal("transport recovery left new launches permanently unconfigured")
		case <-time.After(5 * time.Millisecond):
		}
	}
	if calls.Load() != 2 {
		t.Fatalf("unexpected preparation attempts: %d", calls.Load())
	}
	for _, err := range []error{
		&knownhosts.KeyError{Want: []knownhosts.KnownKey{{}}}, &runta.APIError{Status: 401}, &runta.APIError{Status: 403},
		&runta.APIError{Status: 400, Code: "invalid_argument"}, &runta.APIError{Status: 402},
		&runta.APIError{Status: 409, Code: "balance_exhausted"}, fmt.Errorf("prepare: %w", account.ErrRuntaAccountRequired),
		fmt.Errorf("prepare: %w", byoc.ErrIdentityMismatch), cloudstate.ErrDisabled, context.Canceled, nil,
	} {
		if transientPreparationFailure(err) {
			t.Fatalf("automatically retrying a failure only the user can fix: %v", err)
		}
	}
	// FEN-97: failures a manual Retry cured, seen in the field.
	for _, err := range []error{
		&runta.APIError{Status: 520}, &runta.APIError{Status: 503}, &runta.APIError{Status: 429},
		fmt.Errorf("terminal service upload verification failed: %w", io.EOF),
		fmt.Errorf("remote terminal channel disconnected"), context.DeadlineExceeded,
	} {
		if !transientPreparationFailure(err) {
			t.Fatalf("a failure Retry cures waits for a click: %v", err)
		}
	}
}

func TestFailedPreparationReconnectsWithoutRetryClick(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	manager := account.New(ctx, &testCredentials{token: "fixture"}, "")
	if err := manager.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int64
	release := make(chan struct{})
	controller := &Controller{
		Account: manager, Connectivity: connectivity.NewMonitor(func() bool { return true }, time.Hour),
		Prepare: func(context.Context, account.Principal, io.Writer) error {
			if calls.Add(1) == 1 {
				return &runta.APIError{Status: 520}
			}
			<-release
			return nil
		},
	}
	controller.Start(ctx)
	for state := controller.runtimeSnapshot(); !(state.Stage == "failed" && state.Retrying); state = controller.runtimeSnapshot() {
		if calls.Load() > 1 {
			t.Fatal("retried before reporting the scheduled retry")
		}
		select {
		case <-ctx.Done():
			t.Fatal("failed preparation not marked as retrying")
		case <-time.After(time.Millisecond):
		}
	}
	close(release)
	for controller.runtimeSnapshot().Stage != "ready" {
		select {
		case <-ctx.Done():
			t.Fatal("Runta 5xx left the cloud computer failed until a Retry click")
		case <-time.After(5 * time.Millisecond):
		}
	}
	if calls.Load() != 2 {
		t.Fatalf("unexpected preparation attempts: %d", calls.Load())
	}
}

func TestPreparationSingleFlightAndLogoutCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	manager := account.New(ctx, &testCredentials{token: "private"}, "")
	if err := manager.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	entered, stopped := make(chan struct{}), make(chan struct{})
	var calls atomic.Int64
	c := &Controller{Account: manager, Prepare: func(ctx context.Context, principal account.Principal, w io.Writer) error {
		if principal.Token != "private" || principal.Kind != account.PrincipalRunta {
			t.Error("incorrect credential")
		}
		calls.Add(1)
		close(entered)
		io.WriteString(w, "{\"type\":\"runtime_progress\",\"runtime_id\":\"shared\",\"stage\":\"connecting\"}\n")
		<-ctx.Done()
		close(stopped)
		return ctx.Err()
	}}
	var group sync.WaitGroup
	for i := 0; i < 16; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			if _, err := c.ensureRuntime(ctx, json.RawMessage(`{}`)); err != nil {
				t.Error(err)
			}
		}()
	}
	group.Wait()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("preparation did not start")
	}
	if calls.Load() != 1 {
		t.Fatal("duplicate preparation", calls.Load())
	}
	if err := manager.Logout(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("old account preparation survived logout")
	}
	if got := c.runtimeSnapshot(); got.Stage != "idle" || got.RuntimeID != "" {
		t.Fatalf("old account runtime leaked: %+v", got)
	}
	if _, err := c.ensureRuntime(ctx, nil); err == nil {
		t.Fatal("signed-out preparation allowed")
	}
}

func TestUninstallQuiesceDrainsPreparationAndPreventsRecreation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	manager := account.New(ctx, &testCredentials{token: "fixture"}, "")
	if err := manager.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	entered, cancelled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var calls atomic.Int64
	c := &Controller{Account: manager, Prepare: func(ctx context.Context, _ account.Principal, _ io.Writer) error {
		calls.Add(1)
		close(entered)
		<-ctx.Done()
		close(cancelled)
		<-release
		return ctx.Err()
	}}
	if _, err := c.ensureRuntime(ctx, nil); err != nil {
		t.Fatal(err)
	}
	<-entered
	if _, err := c.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- c.QuiescePreparation(ctx) }()
	<-cancelled
	select {
	case <-done:
		t.Fatal("quiesce returned before preparation cleanup")
	default:
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, err := c.ensureRuntime(ctx, nil); err == nil {
		t.Fatal("runtime recreated while uninstalling")
	}
	if calls.Load() != 1 {
		t.Fatal("queued reconciliation escaped uninstall barrier")
	}
	_, principal, _, ok := manager.Session()
	if !ok || principal.Token != "fixture" {
		t.Fatal("recovery credentials deleted before cloud confirmation")
	}
}
func TestPersistentUninstallBlocksPreparationAfterDaemonRestart(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	manager := account.New(ctx, &testCredentials{token: "fixture"}, "")
	_ = manager.Restore(ctx)
	c := &Controller{Account: manager, PreparationBlocked: func() bool { return true }, Prepare: func(context.Context, account.Principal, io.Writer) error {
		t.Error("recreated runtime after restart")
		return nil
	}}
	if _, err := c.ensureRuntime(ctx, nil); err == nil {
		t.Fatal("persisted uninstall ignored")
	}
	c.Additional = map[string]control.Handler{"settings.set": func(context.Context, json.RawMessage) (any, error) {
		t.Error("settings changed during uninstall")
		return nil, nil
	}, "uninstall.plan": func(context.Context, json.RawMessage) (any, error) { return "available", nil }}
	handlers := c.Handlers()
	if _, err := handlers["settings.set"](ctx, nil); err == nil {
		t.Fatal("mutation allowed")
	}
	if _, err := handlers["uninstall.plan"](ctx, nil); err != nil {
		t.Fatal("recovery disabled", err)
	}
}

func TestUnauthorizedPreparationOffersAccountLogin(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	store := &testCredentials{token: "fixture"}
	manager := account.New(ctx, store, "")
	_ = manager.Restore(ctx)
	c := &Controller{Account: manager, Prepare: func(context.Context, account.Principal, io.Writer) error { return &runta.APIError{Status: 401} }}
	if _, err := c.ensureRuntime(ctx, nil); err != nil {
		t.Fatal(err)
	}
	for {
		changed := manager.Changes()
		state := manager.Snapshot()
		if state.Status == "signed_out" {
			if state.Error != "session_expired" {
				t.Fatal(state)
			}
			break
		}
		select {
		case <-changed:
		case <-ctx.Done():
			t.Fatal("preparation failure did not restore sign-in entry")
		}
	}
	if token, _ := store.Read(ctx); token != "fixture" {
		t.Fatal("stored credential removed before reauthorization")
	}
}

func TestLoginCannotRaceActiveUninstall(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	store := &testCredentials{token: "fixture"}
	manager := account.New(ctx, store, "")
	_ = manager.Restore(ctx)
	c := &Controller{Account: manager, LoginAllowed: func() bool { return false }}
	if _, err := c.Handlers()["account.login"](ctx, json.RawMessage(`{"reauthenticate":true}`)); err == nil {
		t.Fatal("login started while uninstall was active")
	}
	if manager.Snapshot().Status != "authorized" {
		t.Fatal("rejected login modified account")
	}
}

// A saved preference is not proof that its asynchronous configuration completed.
func TestReconciliationGenerationsFenceQueuedConfiguration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	manager := account.New(ctx, &testCredentials{token: "fixture"}, "")
	if err := manager.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	entered := make(chan int64, 3)
	release := make(chan struct{}, 3)
	var calls atomic.Int64
	c := &Controller{Account: manager, Prepare: func(ctx context.Context, _ account.Principal, w io.Writer) error {
		n := calls.Add(1)
		entered <- n
		select {
		case <-release:
		case <-ctx.Done():
			return ctx.Err()
		}
		_, err := io.WriteString(w, "{\"type\":\"runtime_progress\",\"runtime_id\":\"shared\",\"stage\":\"agents_installed\",\"status\":\"ready\"}\n")
		return err
	}}
	waitEntered := func() {
		t.Helper()
		select {
		case <-entered:
		case <-ctx.Done():
			t.Fatal("configuration did not start")
		}
	}
	waitReady := func() RuntimeState {
		t.Helper()
		ticker := time.NewTicker(time.Millisecond)
		defer ticker.Stop()
		for {
			s := c.runtimeSnapshot()
			if s.Stage == "ready" && !s.Running && !s.Pending {
				return s
			}
			select {
			case <-ticker.C:
			case <-ctx.Done():
				t.Fatal("configuration did not complete")
			}
		}
	}
	if _, err := c.ensureRuntime(ctx, nil); err != nil {
		t.Fatal(err)
	}
	waitEntered()
	initial := c.runtimeSnapshot()
	if initial.Generation == 0 || initial.Pending {
		t.Fatal(initial)
	}
	// Multiple choices while one operation is executing coalesce into one run.
	for i := 0; i < 3; i++ {
		if _, err := c.Reconcile(ctx); err != nil {
			t.Fatal(err)
		}
	}
	queued := c.runtimeSnapshot()
	if !queued.Pending || queued.Generation != initial.Generation || !queued.Running {
		t.Fatal(queued)
	}
	release <- struct{}{}
	waitEntered()
	next := c.runtimeSnapshot()
	if next.Generation <= initial.Generation || next.Pending || !next.Running || len(next.Events) != 0 {
		t.Fatalf("stale completion leaked into next run: %+v", next)
	}
	release <- struct{}{}
	ready := waitReady()
	if ready.Generation != next.Generation || ready.RuntimeID != "shared" || calls.Load() != 2 {
		t.Fatal(ready, calls.Load())
	}
	if _, err := c.ensureRuntime(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if c.runtimeSnapshot().Generation != ready.Generation {
		t.Fatal("readiness check created new configuration")
	}
}

func TestFailedPreparationKeepsGenerationAndRetryAdvances(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	manager := account.New(ctx, &testCredentials{token: "fixture"}, "")
	if err := manager.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	c := &Controller{Account: manager, Prepare: func(context.Context, account.Principal, io.Writer) error { return io.ErrUnexpectedEOF }}
	if _, err := c.ensureRuntime(ctx, nil); err != nil {
		t.Fatal(err)
	}
	waitFailure := func() RuntimeState {
		t.Helper()
		ticker := time.NewTicker(time.Millisecond)
		defer ticker.Stop()
		for {
			state := c.runtimeSnapshot()
			if !state.Running && state.Stage == "failed" {
				return state
			}
			select {
			case <-ticker.C:
			case <-ctx.Done():
				t.Fatal("missing failed completion")
			}
		}
	}
	first := waitFailure()
	if first.Generation == 0 || first.Error == "" {
		t.Fatal(first)
	}
	if _, err := c.retryRuntime(ctx, nil); err != nil {
		t.Fatal(err)
	}
	second := waitFailure()
	if second.Generation <= first.Generation || second.Pending {
		t.Fatal(first, second)
	}
	if err := manager.Logout(ctx); err != nil {
		t.Fatal(err)
	}
	signedOut := c.runtimeSnapshot()
	if signedOut.Generation != 0 || signedOut.Pending || len(signedOut.Events) != 0 {
		t.Fatal("previous account execution leaked", signedOut)
	}
}

func TestCloudQuiesceDrainsAndKeepsLocalControlsAvailable(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	manager := account.New(ctx, &testCredentials{token: "fixture"}, "")
	if err := manager.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	_, _, epoch, _ := manager.Session()
	entered, released := make(chan struct{}), make(chan struct{})
	var calls atomic.Int64
	c := &Controller{Account: manager, Prepare: func(ctx context.Context, _ account.Principal, _ io.Writer) error {
		calls.Add(1)
		close(entered)
		<-ctx.Done()
		<-released
		return ctx.Err()
	}}
	if _, err := c.ensureRuntime(ctx, nil); err != nil {
		t.Fatal(err)
	}
	<-entered
	c.mu.Lock()
	c.runtime.RuntimeID = "shared"
	c.mu.Unlock()
	if err := c.QuiesceCloud(ctx, epoch, "other"); err == nil {
		t.Fatal("wrong runtime paused preparation")
	}
	c.mu.Lock()
	wronglyPaused := c.cloudPaused
	c.mu.Unlock()
	if wronglyPaused {
		t.Fatal("rejected runtime changed preparation admission")
	}
	if _, err := c.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	paused := make(chan error, 1)
	go func() { paused <- c.QuiesceCloud(ctx, epoch, "shared") }()
	for {
		c.mu.Lock()
		stopping := c.cloudPaused
		c.mu.Unlock()
		if stopping {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("pause not started")
		case <-time.After(time.Millisecond):
		}
	}
	if _, err := c.ensureRuntime(ctx, nil); err == nil {
		t.Fatal("cloud preparation restarted while draining")
	}
	select {
	case <-paused:
		t.Fatal("quiesce returned before preparation drained")
	default:
	}
	close(released)
	if err := <-paused; err != nil {
		t.Fatal(err)
	}
	if c.runtimeSnapshot().Stage != "disabled" || calls.Load() != 1 {
		t.Fatal("queued preparation escaped pause")
	}
	c.Additional = map[string]control.Handler{
		"settings.set": func(context.Context, json.RawMessage) (any, error) { return "available", nil },
		"sessions.browser": func(context.Context, json.RawMessage) (any, error) {
			t.Error("browser session escaped pause")
			return nil, nil
		},
		"agent.login.start": func(context.Context, json.RawMessage) (any, error) { t.Error("login escaped pause"); return nil, nil },
	}
	handlers := c.Handlers()
	if _, err := handlers["settings.set"](ctx, nil); err != nil {
		t.Fatal("local settings blocked", err)
	}
	for _, method := range []string{"sessions.browser", "agent.login.start"} {
		if _, err := handlers[method](ctx, nil); err == nil {
			t.Fatal("cloud operation allowed", method)
		}
	}
	if manager.Snapshot().Status != "authorized" {
		t.Fatal("cloud pause removed local login")
	}
	if err := c.ResumeCloud(epoch + 1); err == nil {
		t.Fatal("foreign account resumed lifecycle")
	}
	if err := c.ResumeCloud(epoch); err != nil {
		t.Fatal(err)
	}
	if state := c.runtimeSnapshot(); state.Stage != "idle" || state.Running {
		t.Fatal(state)
	}
}

func TestIntentionalCloudDeletionRestoresWithoutPreparationError(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	manager := account.New(ctx, &testCredentials{token: "fixture"}, "")
	if err := manager.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int64
	c := &Controller{Account: manager, Prepare: func(context.Context, account.Principal, io.Writer) error { calls.Add(1); return cloudstate.ErrDisabled }}
	if _, err := c.ensureRuntime(ctx, nil); err != nil {
		t.Fatal(err)
	}
	for {
		state := c.runtimeSnapshot()
		if !state.Running {
			if state.Stage != "disabled" || state.Error != "" || len(state.Events) != 0 {
				t.Fatal(state)
			}
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("restore did not complete")
		case <-time.After(time.Millisecond):
		}
	}
	if _, err := c.ensureRuntime(ctx, nil); err == nil {
		t.Fatal("automatic creation allowed")
	}
	if calls.Load() != 1 || manager.Snapshot().Status != "authorized" {
		t.Fatal("restoration changed login or retried preparation")
	}
}

func TestOfflinePausesPreparationAndReconnectRecoversAutomatically(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	manager := account.New(ctx, &testCredentials{token: "fixture"}, "")
	if err := manager.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	var online atomic.Bool
	online.Store(false)
	network := connectivity.NewMonitor(online.Load, 10*time.Millisecond)
	var calls atomic.Int64
	entered := make(chan int64, 4)
	release := make(chan struct{}, 4)
	c := &Controller{
		Account:      manager,
		Connectivity: network,
		Prepare: func(ctx context.Context, _ account.Principal, w io.Writer) error {
			n := calls.Add(1)
			entered <- n
			select {
			case <-release:
				_, err := io.WriteString(w, "{\"type\":\"runtime_progress\",\"runtime_id\":\"shared\",\"stage\":\"agents_installed\",\"status\":\"ready\"}\n")
				return err
			case <-ctx.Done():
				return ctx.Err()
			}
		},
	}
	c.Start(ctx)

	waitStage := func(want string) RuntimeState {
		t.Helper()
		ticker := time.NewTicker(2 * time.Millisecond)
		defer ticker.Stop()
		for {
			state := c.runtimeSnapshot()
			if state.Stage == want && !state.Running {
				return state
			}
			select {
			case <-ticker.C:
			case <-ctx.Done():
				t.Fatalf("timed out waiting for stage %q (last=%+v)", want, c.runtimeSnapshot())
			}
		}
	}

	initial := waitStage("offline")
	if !initial.Offline || initial.Error != "" || calls.Load() != 0 {
		t.Fatalf("offline startup invoked prepare or reported error: %+v calls=%d", initial, calls.Load())
	}
	rawState, err := c.Handlers()["state.get"](ctx, nil)
	if err != nil || rawState.(map[string]any)["online"] != false {
		t.Fatalf("expected online=false in state.get, got %v %v", rawState, err)
	}

	// Reconnecting starts preparation automatically without manual retry.
	online.Store(true)
	network.Refresh()
	select {
	case n := <-entered:
		if n != 1 {
			t.Fatalf("unexpected call count %d", n)
		}
	case <-ctx.Done():
		t.Fatal("preparation did not start on reconnect")
	}

	// Queue a configuration change, then drop offline mid-preparation:
	// in-flight work cancels immediately, does not report failed, and does not spin offline.
	if _, err := c.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	online.Store(false)
	network.Refresh()
	disconnected := waitStage("offline")
	if !disconnected.Offline || disconnected.Error != "" {
		t.Fatalf("mid-flight disconnect misclassified as failure: %+v", disconnected)
	}
	time.Sleep(30 * time.Millisecond)
	if calls.Load() != 1 {
		t.Fatalf("offline controller kept retrying prepare: calls=%d", calls.Load())
	}

	// Coming back online resumes the queued reconciliation automatically and reaches ready.
	online.Store(true)
	network.Refresh()
	select {
	case n := <-entered:
		if n != 2 {
			t.Fatalf("expected second prepare call on reconnect, got %d", n)
		}
	case <-ctx.Done():
		t.Fatal("queued reconciliation did not resume on reconnect")
	}
	release <- struct{}{}
	ready := waitStage("ready")
	if ready.Offline || ready.Error != "" || ready.RuntimeID != "shared" {
		t.Fatalf("unexpected ready state after reconnect: %+v", ready)
	}
}

// A cloud computer deleted outside Fennec leaves the controller "ready" with a
// stale runtime. ReplaceDeletedRuntime must hold off preparation during
// teardown, then prepare again so a replacement is created.
func TestReplaceDeletedRuntimePreparesReplacementAfterTeardown(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	manager := account.New(ctx, &testCredentials{token: "fixture"}, "")
	if err := manager.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	_, _, epoch, _ := manager.Session()
	var calls atomic.Int64
	c := &Controller{Account: manager, Prepare: func(_ context.Context, _ account.Principal, w io.Writer) error {
		id := "old"
		if calls.Add(1) > 1 {
			id = "new"
		}
		io.WriteString(w, `{"type":"runtime_progress","runtime_id":"`+id+`","stage":"agents_installed"}`+"\n")
		return nil
	}}
	waitStage := func(stage, runtimeID string) {
		t.Helper()
		for {
			got := c.runtimeSnapshot()
			if got.Stage == stage && got.RuntimeID == runtimeID && !got.Running {
				return
			}
			if ctx.Err() != nil {
				t.Fatalf("want %s/%s, got %+v", stage, runtimeID, got)
			}
			time.Sleep(time.Millisecond)
		}
	}
	if _, err := c.ensureRuntime(ctx, nil); err != nil {
		t.Fatal(err)
	}
	waitStage("ready", "old")
	if err := c.ReplaceDeletedRuntime(ctx, epoch, "other", func(context.Context) error {
		t.Error("tore down services for a runtime the controller does not use")
		return nil
	}); err == nil {
		t.Fatal("replaced a runtime the controller does not use")
	}
	torn := false
	err := c.ReplaceDeletedRuntime(ctx, epoch, "old", func(context.Context) error {
		torn = true
		if _, err := c.retryRuntime(ctx, nil); err != nil {
			return err
		}
		if c.runtimeSnapshot().Running {
			t.Error("prepared during teardown of the deleted runtime")
		}
		return nil
	})
	if err != nil || !torn {
		t.Fatalf("replacement failed: torn=%v err=%v", torn, err)
	}
	waitStage("ready", "new")
	if calls.Load() != 2 {
		t.Fatalf("expected exactly one replacement preparation, got %d", calls.Load()-1)
	}
}

func TestReplaceDeletedRuntimeRespectsFennecDeletion(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	manager := account.New(ctx, &testCredentials{token: "fixture"}, "")
	if err := manager.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	_, _, epoch, _ := manager.Session()
	c := &Controller{Account: manager, Prepare: func(context.Context, account.Principal, io.Writer) error { return nil }}
	c.runtime = RuntimeState{Epoch: epoch, Stage: "disabled", RuntimeID: "old"}
	c.cloudPaused, c.cloudPausedEpoch = true, epoch
	if err := c.ReplaceDeletedRuntime(ctx, epoch, "old", func(context.Context) error {
		t.Error("tore down a cloud paused by a Fennec deletion")
		return nil
	}); err == nil {
		t.Fatal("replaced a cloud paused by a Fennec deletion")
	}
}

// FEN-620: a short network drop cancels the preparation in flight, and the
// network is back before the cancelled preparation reports. That cancel was
// filed as a failure no retry covers (context.Canceled), so the computer
// stayed Offline until the person did something. It is an offline pause.
func TestOfflineBlipDuringPreparationRetriesWhenBackOnline(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	manager := account.New(ctx, &testCredentials{token: "fixture"}, "")
	if err := manager.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	var online atomic.Bool
	online.Store(true)
	network := connectivity.NewMonitor(online.Load, 10*time.Millisecond)
	var calls atomic.Int64
	entered := make(chan int64, 4)
	c := &Controller{
		Account:      manager,
		Connectivity: network,
		Prepare: func(ctx context.Context, _ account.Principal, w io.Writer) error {
			n := calls.Add(1)
			entered <- n
			if n > 1 {
				_, err := io.WriteString(w, "{\"type\":\"runtime_progress\",\"runtime_id\":\"shared\",\"stage\":\"agents_installed\",\"status\":\"ready\"}\n")
				return err
			}
			<-ctx.Done()
			// The network came back before this preparation reported.
			online.Store(true)
			return ctx.Err()
		},
	}
	c.Start(ctx)
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("preparation did not start")
	}
	online.Store(false)
	network.Refresh()
	select {
	case n := <-entered:
		if n != 2 {
			t.Fatalf("unexpected call count %d", n)
		}
	case <-ctx.Done():
		t.Fatalf("no retry after the network came back: %+v", c.runtimeSnapshot())
	}
	for {
		state := c.runtimeSnapshot()
		if state.Stage == "ready" && !state.Running {
			if state.Error != "" || state.Offline {
				t.Fatalf("unexpected ready state: %+v", state)
			}
			return
		}
		select {
		case <-time.After(2 * time.Millisecond):
		case <-ctx.Done():
			t.Fatalf("never ready: %+v", c.runtimeSnapshot())
		}
	}
}
