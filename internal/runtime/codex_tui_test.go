package runtime

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func codexTaskDB(t *testing.T, file, schema string) *sql.DB {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", file)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err = db.Exec(schema); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestCodexTUITasksListAndAttach(t *testing.T) {
	home := appServerHome(t, false)
	cwd := filepath.Join(home, ".fen", launchID)
	if err := os.MkdirAll(cwd, 0700); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(home, ".local/fennec/launches", launchID+".json"), `{"id":"brisk-falcon","agent":"codex"}`, time.Time{})
	base := filepath.Join(home, ".codex")
	sock := CodexAppServerSocket(base)
	state := codexTaskDB(t, filepath.Join(base, "state_5.sqlite"), `
CREATE TABLE threads(id TEXT PRIMARY KEY, cwd TEXT, name TEXT, source TEXT, originator TEXT DEFAULT 'codex-tui', thread_source TEXT DEFAULT 'user', preview TEXT DEFAULT '', rollout_path TEXT DEFAULT '', created_at INTEGER DEFAULT 3, updated_at INTEGER DEFAULT 4, archived INTEGER DEFAULT 0);`)
	history := codexTaskDB(t, filepath.Join(base, "thread_history_1.sqlite"), `
CREATE TABLE thread_items(thread_id TEXT, item_type TEXT, item_json TEXT, updated_at_ordinal INTEGER PRIMARY KEY);
CREATE TABLE thread_turns(thread_id TEXT, status TEXT, rollout_ordinal INTEGER);`)
	const nested = "01a24213-ee9a-7791-8d53-9fa1ed530705"
	const unrelated = "01a24213-ee9a-7791-8d53-9fa1ed530706"
	const archived = "01a24213-ee9a-7791-8d53-9fa1ed530707"
	for id, name := range map[string]string{conversationA: "Main", conversationB: "Design", nested: "Review", unrelated: "Private", archived: "Old"} {
		if _, err := state.Exec("INSERT INTO threads(id,cwd,name,source) VALUES(?,?,?,'cli')", id, cwd, name); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := state.Exec("UPDATE threads SET archived=1 WHERE id=?", archived); err != nil {
		t.Fatal(err)
	}
	// The local server reports the first connected client as originator.
	if _, err := state.Exec("UPDATE threads SET source='vscode', originator='fennec' WHERE id IN (?,?)", conversationA, nested); err != nil {
		t.Fatal(err)
	}
	if _, err := history.Exec("INSERT INTO thread_turns VALUES(?,'inProgress',3)", conversationB); err != nil {
		t.Fatal(err)
	}
	add := func(parent, id string, server, tool, status string) {
		data, _ := json.Marshal(map[string]any{"type": "mcpToolCall", "server": server, "tool": tool, "arguments": "private argument", "status": status, "result": map[string]any{"content": []any{map[string]any{"type": "text", "text": fmt.Sprintf(`{"threadId":%q}`, id)}}}})
		if _, err := history.Exec("INSERT INTO thread_items(thread_id,item_type,item_json) VALUES(?,'mcpToolCall',?)", parent, string(data)); err != nil {
			t.Fatal(err)
		}
	}
	add(conversationA, conversationB, "codex_tui", "create_thread", "completed")
	add(conversationB, nested, "codex_tui", "create_thread", "completed")
	add(conversationA, archived, "codex_tui", "create_thread", "completed")
	add(conversationA, unrelated, "codex_tui", "create_thread", "failed")
	add(conversationA, unrelated, "codex_tui", "send_message_to_thread", "completed")
	add(conversationA, unrelated, "other", "create_thread", "completed")
	active, resumed := true, false
	starts := 0
	rt := NewLocalRuntime(home)
	rt.Query = func(_ context.Context, method string, _ any) (json.RawMessage, error) {
		if method != "terminal.list" {
			t.Fatal(method)
		}
		if resumed {
			return json.RawMessage(fmt.Sprintf(`{"terminals":[{"address":"t2","state":"live","cwd":%q,"labels":{"fennec.session":"other-terminal","fennec.agent":"codex"}}]}`, cwd)), nil
		}
		if !active {
			return json.RawMessage(`{"terminals":[]}`), nil
		}
		return json.RawMessage(fmt.Sprintf(`{"terminals":[{"address":"t1","state":"live","cwd":%q,"labels":{"fennec.session":"brisk-falcon","fennec.agent":"codex"}}]}`, cwd)), nil
	}
	rt.connectCodex = func(_ context.Context, h, dir string) error {
		starts++
		if h != home || dir != base {
			t.Fatalf("wrong store %s", dir)
		}
		_, stop := startFakeCodexAppServer(t, sock, []codexAppServerThread{
			{ID: conversationA, Name: "Main", Cwd: cwd, Source: "vscode", Originator: "fennec"},
			{ID: conversationB, Name: "Design", Cwd: cwd, Source: "cli", Originator: "codex-tui"},
			{ID: nested, Name: "Review", Cwd: cwd, Source: "vscode", Originator: "fennec"},
			{ID: unrelated, Name: "Private", Cwd: cwd, Source: "cli", Originator: "codex-tui"},
			{ID: archived, Name: "Private side chat", Cwd: cwd, Source: "vscode", ThreadSource: "tui_side_chat"},
		}, nil)
		t.Cleanup(stop)
		return nil
	}
	check := func(t *testing.T, want int) map[string]LocalTerminal {
		t.Helper()
		invalidateCodexAppServerCache(home)
		raw, err := rt.List(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		var result struct{ Terminals []LocalTerminal }
		if json.Unmarshal(raw, &result) != nil || len(result.Terminals) != want || bytes.Contains(bytes.ToLower(raw), []byte("private")) {
			t.Fatalf("listing: %s", raw)
		}
		tasks := map[string]LocalTerminal{}
		for _, row := range result.Terminals {
			tasks[row.Title] = row
		}
		return tasks
	}
	rows := check(t, 3)
	id, _ := codexThreadSessionID(conversationB)
	target := rows["Design"]
	if target.Labels["fennec.session"] != id || !bytes.Contains(target.Status, []byte("working")) || rows["Review"].Address == "" || starts != 0 {
		t.Fatalf("unexpected tasks %+v, starts %d", rows, starts)
	}
	if _, err := rt.Terminal(t.Context(), target.Address, strings.ReplaceAll(unrelated, "-", "")); err == nil || starts != 0 {
		t.Fatal("unverified thread started a server")
	}
	other := CodexAppServerSocket(filepath.Join(home, ".local/fennec/chatgpt/codex"))
	_, stopOther := startFakeCodexAppServer(t, other, []codexAppServerThread{{ID: conversationB, Cwd: cwd, Name: "Private account"}}, nil)
	defer stopOther()
	if got := check(t, 3)["Design"].Address; got != target.Address {
		t.Fatal("matched the same ID in another account")
	}
	terminal, err := rt.Terminal(t.Context(), target.Address, id)
	if err != nil || terminal.ID != id || starts != 1 {
		t.Fatalf("resolve: %+v %v, starts %d", terminal, err, starts)
	}
	if got := check(t, 3)["Design"].Address; got != target.Address {
		t.Fatal("task identity changed with socket", got)
	}
	active = false
	check(t, 2)
	writeFixture(t, filepath.Join(home, ".local/fennec/launches/other-terminal.json"), fmt.Sprintf(`{"id":"other-terminal","agent":"codex","arguments":["resume",%q]}`, conversationB), time.Time{})
	resumed = true
	if got := check(t, 2)["Design"]; got.Address != "" {
		t.Fatal("duplicated a task already resumed in a terminal")
	}
	resumed = false
	stopOther()
	bin := filepath.Join(home, ".local/fennec/node/bin/codex")
	writeFixture(t, bin, "#!/bin/sh\nprintf '%s\\n' \"$CODEX_HOME\" \"$@\"\n", time.Time{})
	if err := os.Chmod(bin, 0700); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	code, err := rt.Attach(t.Context(), target.Address, id, strings.NewReader(""), &out, &out)
	want := append([]string{base}, codexAppServerAttachArgs(sock, cwd, conversationB)...)
	if code != 0 || err != nil || !slices.Equal(strings.Split(strings.TrimSpace(out.String()), "\n"), want) {
		t.Fatalf("attach %d %v: %s", code, err, out.String())
	}
	if _, err := rt.Stop(t.Context(), target.Address, id); err != nil {
		t.Fatal(err)
	}
	if _, err := state.Exec("UPDATE threads SET archived=1 WHERE id=?", conversationB); err != nil {
		t.Fatal(err)
	}
	if got := check(t, 1)["Review"]; got.Address != rows["Review"].Address {
		t.Fatal("archiving a task hid its independently created peer")
	}
}

func TestCodexTUILaunchSharesOnlyInteractiveSessions(t *testing.T) {
	for _, native := range []bool{false, true} {
		home := appServerHome(t, native)
		base := filepath.Join(home, ".codex")
		if native {
			base = filepath.Join(home, ".local/fennec/native/codex")
		}
		rt := NewLocalRuntime(home)
		calls := 0
		rt.connectCodex = func(_ context.Context, h, dir string) error {
			calls++
			if h != home || dir != base {
				t.Fatalf("wrong store %s", dir)
			}
			return nil
		}
		req := LocalLaunch{Agent: "codex", ID: launchID, LocalDirectory: "/", Arguments: []string{literalPrompt}}
		rt.Lookup = func(string) (string, error) { return "/mock/codex", nil }
		rt.Query = nil
		rt.Run = func(_ context.Context, args ...string) ([]byte, error) {
			if args[0] == "ls" {
				return []byte(`{"terminals":[]}`), nil
			}
			i := slices.Index(args, "--remote")
			if i < 0 || args[i+1] != "unix://" || args[len(args)-1] != literalPrompt || slices.Contains(args, "--no-daemon") {
				t.Fatal(args)
			}
			return []byte(`{"address":"t1","state":"live"}`), nil
		}
		if _, err := rt.Launch(t.Context(), req); err != nil {
			t.Fatal(err)
		}
		for _, args := range [][]string{{"--no-daemon"}, {"--remote", "unix:///tmp/other"}, {"exec", "test"}, {"--worktree"}, {"--add-dir", "/work"}, {"resume", conversationA}, {"fork", conversationA}} {
			if slices.Contains(rt.codexTUIArgs(t.Context(), req, args), "unix://") {
				t.Fatal("changed mode", args)
			}
		}
		if calls != 1 {
			t.Fatal("unexpected server starts", calls)
		}
		if !slices.Contains(rt.codexTUIArgs(t.Context(), req, []string{"--model", "review", "--", "--no-daemon"}), "unix://") {
			t.Fatal("treated model or prompt text as a CLI command")
		}
		rt.connectCodex = func(context.Context, string, string) error { return errors.New("older Codex") }
		if !slices.Equal(rt.codexTUIArgs(t.Context(), req, nil), []string{"--no-daemon"}) {
			t.Fatal("lost embedded fallback")
		}
	}
}
