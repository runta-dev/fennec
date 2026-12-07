package fenbase

import (
	"context"
	"errors"
	"fennec/internal/board"
	"fennec/internal/ingestion"
	"fennec/internal/threadrunner"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"time"
)

type monitorRuntime struct {
	supervisor *ingestion.Supervisor
	cancel     context.CancelFunc
	done       chan struct{}
	epoch      uint64
	revisions  map[string]int
}

func (server *Server) maintainMonitors(ctx context.Context) {
	runtimes := map[string]*monitorRuntime{}
	defer func() {
		for _, runtime := range runtimes {
			runtime.cancel()
		}
		for _, runtime := range runtimes {
			<-runtime.done
		}
		for id := range runtimes {
			server.monitors.Delete(id)
		}
	}()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		state := server.Store.Snapshot()
		for id, runtime := range runtimes {
			workspace := state.Workspaces[id]
			if state.Boards[id].MonitorEpoch != runtime.epoch || state.Users[workspace.Owner].Epoch != runtime.epoch {
				runtime.cancel()
				<-runtime.done
				delete(runtimes, id)
				server.monitors.Delete(id)
			}
		}
		for id, config := range state.Boards {
			workspace := state.Workspaces[id]
			user := state.Users[workspace.Owner]
			if config.MonitorSession == "" || config.MonitorEpoch != user.Epoch || !canAccess(user, workspace) {
				continue
			}
			store, err := server.scopedBoard(user, workspace)
			if err != nil {
				continue
			}
			declarations, err := store.Watchers(config.Project)
			if err != nil {
				continue
			}
			runtime := runtimes[id]
			if runtime == nil {
				child, cancel := context.WithCancel(ctx)
				runtime = &monitorRuntime{supervisor: &ingestion.Supervisor{Sink: threadrunner.BoardSink{Store: store}}, cancel: cancel, done: make(chan struct{}), epoch: user.Epoch, revisions: map[string]int{}}
				runtimes[id] = runtime
				server.monitors.Store(id, runtime.supervisor)
				go func(runtime *monitorRuntime) { defer close(runtime.done); runtime.supervisor.Run(child) }(runtime)
			}
			wanted := map[string]bool{}
			for _, declaration := range declarations.Active() {
				watcher := threadrunner.NewWatcher(store, config.Project, declaration)
				watcher.Execute = func(run context.Context, command []string, directory string) ([]byte, error) {
					if directory != "" && directory != "." {
						return nil, errors.New("monitor directory must be workspace root")
					}
					current := server.Store.Snapshot()
					if current.Boards[id].MonitorEpoch != config.MonitorEpoch || current.Users[user.ID].Epoch != config.MonitorEpoch {
						return nil, errors.New("monitor authorization revoked")
					}
					if err := server.monitorExecutionReady(config.MonitorSession); err != nil {
						return nil, err
					}
					result, err := server.execute(run, &peer{user: user, epoch: config.MonitorEpoch}, current.Sessions[config.MonitorSession], command)
					if err == nil && (result.Exit != 0 || result.Error != "") {
						err = fmt.Errorf("monitor command failed: exit=%d %s", result.Exit, result.Error)
					}
					return []byte(result.Output), err
				}
				watcher.ExecuteScript = func(run context.Context, declaration board.Watcher, source, statePath string, environment []string, stdout, stderr io.Writer) error {
					current := server.Store.Snapshot()
					if current.Boards[id].MonitorEpoch != config.MonitorEpoch || current.Users[user.ID].Epoch != config.MonitorEpoch {
						return errors.New("monitor authorization revoked")
					}
					return server.executeMonitorScript(run, &peer{user: user, epoch: config.MonitorEpoch}, workspace, current.Sessions[config.MonitorSession], declaration, environment, stdout, stderr)
				}
				key := watcher.Spec().Key()
				watcher.Logf = func(format string, args ...any) { runtime.supervisor.Logf(key, format, args...) }
				wanted[key] = true
				if revision, exists := runtime.revisions[key]; exists && revision != declaration.Rev {
					runtime.supervisor.Unregister(key)
				}
				runtime.revisions[key] = declaration.Rev
				runtime.supervisor.Register(watcher)
			}
			for _, key := range runtime.supervisor.Keys() {
				if !wanted[key] {
					runtime.supervisor.Unregister(key)
					delete(runtime.revisions, key)
				}
			}
			threadrunner.HandleRequests(ctx, runtime.supervisor, store)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

type scopedMonitorControl struct {
	server    *Server
	workspace string
	project   string
	authorize func() error
}

func (control scopedMonitorControl) supervisor(key string) (*ingestion.Supervisor, error) {
	if err := control.authorize(); err != nil {
		return nil, err
	}
	if !strings.HasPrefix(key, control.project+"/") {
		return nil, errors.New("monitor outside workspace")
	}
	value, ok := control.server.monitors.Load(control.workspace)
	if !ok {
		return nil, errors.New("monitor supervisor not ready")
	}
	return value.(*ingestion.Supervisor), nil
}

func (control scopedMonitorControl) Status(project string) []ingestion.Status {
	if project != control.project {
		return nil
	}
	supervisor, err := control.supervisor(project + "/")
	if err != nil {
		return nil
	}
	return supervisor.Status(project)
}

func (control scopedMonitorControl) Restart(ctx context.Context, key string) error {
	supervisor, err := control.supervisor(key)
	if err != nil {
		return err
	}
	return supervisor.Restart(ctx, key)
}

func (control scopedMonitorControl) ProbeNow(ctx context.Context, key string) (ingestion.Probe, error) {
	supervisor, err := control.supervisor(key)
	if err != nil {
		return ingestion.Probe{}, err
	}
	return supervisor.ProbeNow(ctx, key)
}

func (server *Server) executeMonitorScript(ctx context.Context, connection *peer, workspace Workspace, session Session, declaration board.Watcher, environment []string, output, stderr io.Writer) error {
	if err := server.monitorExecutionReady(session.ID); err != nil {
		return err
	}
	base := path.Join(".fenbase-monitors", declaration.Name)
	directory := path.Join(base, "src")
	lock := server.workspaceLock(workspace.ID)
	lock.Lock()
	prepare := func() error {
		marker := path.Join(directory, ".keep")
		if _, err := readFile(server.Store.WorkPath(workspace.ID), marker, 0, 1); os.IsNotExist(err) {
			if err := writeFile(server.Store.WorkPath(workspace.ID), workspace.Quota, FileWrite{Path: marker, Data: []byte{}, Mode: 0600}); err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
		for name, body := range declaration.Watch.Files {
			filename := path.Join(directory, name)
			previous, err := readFile(server.Store.WorkPath(workspace.ID), filename, 0, MaxFileBytes)
			if err != nil && !os.IsNotExist(err) {
				return err
			}
			hash := ""
			if err == nil {
				hash = digest(previous)
			}
			if err := writeFile(server.Store.WorkPath(workspace.ID), workspace.Quota, FileWrite{Path: filename, Base: hash, Data: []byte(body), Mode: 0700}); err != nil {
				return err
			}
		}
		marker = path.Join(base, "state", ".keep")
		if _, err := readFile(server.Store.WorkPath(workspace.ID), marker, 0, 1); os.IsNotExist(err) {
			return writeFile(server.Store.WorkPath(workspace.ID), workspace.Quota, FileWrite{Path: marker, Data: []byte{}, Mode: 0600})
		} else {
			return err
		}
	}
	err := prepare()
	lock.Unlock()
	if err != nil {
		return err
	}
	variables := []string{"FENNEC_TRIGGER_STATE=../state"}
	for _, entry := range environment {
		key, _, _ := strings.Cut(entry, "=")
		if key == "FENNEC_TRIGGER" || key == "FENNEC_PROJECT" || key == "FENNEC_TRIGGER_SINCE" || key == "FENNEC_TRIGGER_LAST_FIRE" {
			variables = append(variables, entry)
		}
	}
	command := []string{"sh", "-c", declaration.Watch.Run}
	if declaration.Watch.Run == "" {
		command = []string{"./" + declaration.Watch.FileNames()[0]}
	}
	ctx = context.WithValue(ctx, executionStreamKey{}, &executionStream{output: output, stderr: stderr, directory: directory, environment: variables})
	result, err := server.execute(ctx, connection, session, command)
	if err == nil && (result.Exit != 0 || result.Error != "") {
		return fmt.Errorf("monitor execution failed: exit=%d %s", result.Exit, result.Error)
	}
	return err
}

func (server *Server) monitorExecutionReady(session string) error {
	for _, job := range server.Store.Snapshot().Jobs {
		if job.Session == session && job.State == "unknown" {
			return errors.New("prior monitor execution outcome is unknown; reconcile it before another run")
		}
	}
	return nil
}
