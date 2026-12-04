package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"fennec/internal/agents/owner"
	"fennec/internal/board"
	"fennec/internal/telemetry"
)

func main() {
	if os.Getenv("FENNEC_TEST_MODE") != "1" || os.Getenv("HOME") != "/qa/home" {
		log.Fatal("run only in the isolated QA container")
	}
	if err := serve(); err != nil {
		log.Fatal(err)
	}
}

func serve() error {
	home := os.Getenv("HOME")
	if err := os.MkdirAll(home, 0700); err != nil {
		return err
	}
	store := board.Store{Home: home}
	project, err := store.CreateProject(board.Project{Name: "Telemetry QA", Key: "TQA", Color: "#6b7cff"})
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	modelListener, err := net.Listen("tcp", "127.0.0.1:3425")
	if err != nil {
		return err
	}
	model := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/models" {
			json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{"id": owner.OwnerModels[0], "magpie_label": "QA model"}}})
			return
		}
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, 8<<20))
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "tool_calls": []any{
			map[string]any{"id": "qa_post", "type": "function", "function": map[string]string{"name": "post", "arguments": `{"text":"Telemetry reply"}`}},
			map[string]any{"id": "qa_finish", "type": "function", "function": map[string]string{"name": "finish", "arguments": `{}`}},
		}}}}, "usage": map[string]int{"prompt_tokens": 100, "completion_tokens": 10}})
	})}
	go model.Serve(modelListener)
	defer model.Close()
	binary := filepath.Join(home, ".local/fennec/bin/fennec-terminal")
	if err := os.MkdirAll(filepath.Dir(binary), 0700); err != nil {
		return err
	}
	if err := os.Symlink("/qa/bin/fennec-terminal", binary); err != nil {
		return err
	}
	service := exec.Command(binary, "queue-service", "run")
	service.Env = append(os.Environ(), "FENNEC_AGENDA=off", "FENNEC_WATCHER_REVIEW=off", "FENNEC_DEMAND_REVIEW=off")
	service.Stdout, service.Stderr = io.Discard, io.Discard
	if err := service.Start(); err != nil {
		return err
	}
	finished := make(chan error, 1)
	go func() { finished <- service.Wait() }()
	defer func() {
		_ = service.Process.Signal(syscall.SIGTERM)
		select {
		case <-finished:
		case <-time.After(10 * time.Second):
			_ = service.Process.Kill()
		}
	}()
	mux := http.NewServeMux()
	mux.HandleFunc("/qa/evidence", func(w http.ResponseWriter, r *http.Request) {
		channel, err := store.Main(project.ID)
		if err != nil {
			http.Error(w, "unavailable", 500)
			return
		}
		var messages []map[string]any
		for _, message := range channel.Messages {
			messages = append(messages, map[string]any{"agent": message.Agent, "trace": message.Trace, "traces": message.Traces})
		}
		json.NewEncoder(w).Encode(map[string]any{"project": project.ID, "messages": messages, "health": telemetry.CloudStatus(home)})
	})
	mux.HandleFunc("/v1/", func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "..") {
			http.Error(w, "invalid", 400)
			return
		}
		command := exec.CommandContext(r.Context(), binary, "board-call", r.Method, r.URL.RequestURI())
		command.Stdin = io.LimitReader(r.Body, 1<<20)
		out, err := command.Output()
		if err != nil {
			http.Error(w, "board call failed", 502)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(out)
	})
	server := &http.Server{Addr: ":8080", Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() { <-ctx.Done(); server.Close() }()
	fmt.Println(`{"ready":true,"project":"telemetry-qa","model":"deterministic fixture","guest":"installed queue-service"}`)
	err = server.ListenAndServe()
	if err == http.ErrServerClosed {
		return nil
	}
	return err
}
