//go:build linux

package chatlog

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"fennec/internal/agylog"
)

func subagentHome(t *testing.T) string {
	t.Helper()
	old := localProcRoot
	localProcRoot = t.TempDir()
	t.Cleanup(func() { localProcRoot = old })
	return t.TempDir()
}

func agentFile(t *testing.T, path, body string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func agentDB(t *testing.T, path, schema string) *sql.DB {
	t.Helper()
	agentFile(t, path, "")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(schema); err != nil {
		t.Fatal(err)
	}
	return db
}

func readAgents(t *testing.T, home, agent string) []Subagent {
	t.Helper()
	list, err := LocalSubagents(t.Context(), home, agent, "/work/a", 100, "")
	if err != nil || !list.Supported {
		t.Fatalf("%s: %+v, %v", agent, list, err)
	}
	raw, _ := json.Marshal(list)
	if strings.Contains(string(raw), "private") || strings.Contains(string(raw), home) {
		t.Fatalf("leaked private data: %s", raw)
	}
	return list.Agents
}

func TestSubagentsCodexSelectsRootAndIncludesClosedDescendants(t *testing.T) {
	home := subagentHome(t)
	dir := filepath.Join(home, "custom")
	writeLog := func(id, source string) string {
		return agentFile(t, filepath.Join(dir, "sessions", "rollout-test-"+id+".jsonl"), fmt.Sprintf(`{"type":"session_meta","payload":{"id":%q,"source":%s}}`+"\n", id, source))
	}
	root := writeLog("root", `"cli"`)
	child := writeLog("a", `{"subagent":{"thread_spawn":{"parent_thread_id":"root","agent_nickname":"Live"}}}`)
	guard := writeLog("review", `{"subagent":{"other":"guardian"}}`)
	writeFakeProc(t, localProcRoot, 100, 1, "codex", []string{"CODEX_HOME=" + dir}, "/work/a", map[string]string{"1": guard, "2": child, "4": root})
	if rows := readAgents(t, home, "codex"); len(rows) != 1 || rows[0].Name != "Live" {
		t.Fatalf("live: %+v", rows)
	}
	db := agentDB(t, filepath.Join(dir, "state_5.sqlite"), `
CREATE TABLE threads(id TEXT PRIMARY KEY, agent_nickname TEXT, agent_role TEXT, agent_path TEXT, rollout_path TEXT);
CREATE TABLE thread_spawn_edges(parent_thread_id TEXT, child_thread_id TEXT, status TEXT);
INSERT INTO thread_spawn_edges VALUES ('root','a','open'),('a','b','closed'),('root','c','open'),('other','d','open');
INSERT INTO threads VALUES ('a','Auditor','explorer',null,null),('b',null,'worker','/root/a/check',null),('d','private',null,null,null);`)
	if _, err := db.Exec("UPDATE threads SET rollout_path = ? WHERE id = 'a'", child); err != nil {
		t.Fatal(err)
	}
	agentFile(t, child, `{"type":"session_meta","payload":{"id":"a","source":{"subagent":{"thread_spawn":{"parent_thread_id":"root"}}}}}
{"type":"event_msg","payload":{"type":"task_complete","last_agent_message":"private"}}
{"partial":`)
	want := []Subagent{{ID: "a", Parent: "root", Name: "Auditor", Role: "explorer", State: "done"}, {ID: "b", Parent: "a", Name: "check", Role: "worker", State: "closed", Depth: 1}, {ID: "c", Parent: "root", Name: "c"}}
	if rows := readAgents(t, home, "codex"); !reflect.DeepEqual(rows, want) {
		t.Fatalf("got %+v want %+v", rows, want)
	}
}

func TestSubagentsCodexSharedTUIKeepsPeerTasksSeparate(t *testing.T) {
	home := subagentHome(t)
	dir := filepath.Join(home, "custom")
	store := filepath.Join(home, "sqlite")
	root := agentFile(t, filepath.Join(dir, "sessions", "rollout-test-root.jsonl"), `{"type":"session_meta","payload":{"id":"root","source":"vscode"}}`)
	writeFakeProc(t, localProcRoot, 100, 1, "codex", []string{"CODEX_HOME=" + dir, "CODEX_SQLITE_HOME=" + store}, "/work/a", nil)
	agentFile(t, filepath.Join(localProcRoot, "100/cmdline"), "/bin/codex\x00--remote\x00unix://\x00")
	db := agentDB(t, filepath.Join(store, "state_5.sqlite"), `
CREATE TABLE threads(id TEXT PRIMARY KEY, cwd TEXT DEFAULT '/work/a', source TEXT DEFAULT 'vscode', thread_source TEXT DEFAULT 'user',
  originator TEXT DEFAULT 'codex-tui', archived INTEGER DEFAULT 0, name TEXT, preview TEXT DEFAULT '', rollout_path TEXT DEFAULT '',
  created_at INTEGER DEFAULT 1, updated_at INTEGER DEFAULT 2, agent_nickname TEXT, agent_role TEXT, agent_path TEXT);
INSERT INTO threads(id) VALUES('root'),('peer');
CREATE TABLE thread_spawn_edges(parent_thread_id TEXT, child_thread_id TEXT, status TEXT);
INSERT INTO thread_spawn_edges VALUES ('root','a','open'),('peer','b','open');`)
	if _, err := db.Exec("UPDATE threads SET rollout_path=? WHERE id='root'", root); err != nil {
		t.Fatal(err)
	}
	history := agentDB(t, filepath.Join(store, "thread_history_1.sqlite"), `
CREATE TABLE thread_items(thread_id TEXT, item_type TEXT, item_json TEXT, updated_at_ordinal INTEGER);
INSERT INTO thread_items VALUES('root','mcpToolCall','{"server":"codex_tui","tool":"create_thread","status":"inProgress"}',1);`)
	transcript := func() string { return resolveLocalTranscript(localProcRoot, home, "codex", "/work/a", []int{100}) }
	if path := transcript(); path != "" {
		t.Fatalf("guessed a root before creation completed: %q", path)
	}
	if _, err := history.Exec(`UPDATE thread_items SET updated_at_ordinal=2,
item_json='{"server":"codex_tui","tool":"create_thread","status":"completed","result":{"content":[{"type":"text","text":"{\"threadId\":\"peer\"}"}]}}'`); err != nil {
		t.Fatal(err)
	}
	if path := transcript(); path != root {
		t.Fatalf("got transcript %q, want %q", path, root)
	}
	if rows := readAgents(t, home, "codex"); len(rows) != 1 || rows[0].ID != "a" {
		t.Fatalf("unexpected root children: %+v", rows)
	}
	agentFile(t, root, `{"type":"session_meta","payload":{"id":"other","source":"vscode"}}`)
	if path := transcript(); path != "" {
		t.Fatalf("accepted mismatched rollout %q", path)
	}
}

func TestSubagentsClaudeScopedToPIDAndConversation(t *testing.T) {
	home := subagentHome(t)
	cfg := filepath.Join(home, "custom-claude")
	writeFakeProc(t, localProcRoot, 100, 1, "launcher", nil, "/work/a", nil)
	writeFakeProc(t, localProcRoot, 101, 100, "claude", []string{"CLAUDE_CONFIG_DIR=" + cfg}, "/work/a", nil)
	record := agentFile(t, filepath.Join(cfg, "sessions/101.json"), `{"sessionId":"first","cwd":"/work/a"}`)
	base := filepath.Join(cfg, "projects/-work-a")
	child := filepath.Join(base, "first", "subagents")
	if rows := readAgents(t, home, "claude"); len(rows) != 0 {
		t.Fatalf("empty: %+v", rows)
	}
	agentFile(t, filepath.Join(child, "agent-z.meta.json"), `{"agentType":"Explore","description":"Check\n files","prompt":"private"}`)
	agentFile(t, filepath.Join(child, "agent-z.jsonl"), `{"type":"assistant","message":{"stop_reason":"end_turn","content":"private"}}`)
	agentFile(t, filepath.Join(child, "agent-a.meta.json"), `{"agentType":"Review","parentAgentId":"z"}`)
	agentFile(t, filepath.Join(child, "journal.jsonl"), "private")
	out := agentFile(t, filepath.Join(base, "second", "subagents", "agent-x.jsonl"), "private")
	if err := os.Symlink(out, filepath.Join(child, "agent-link.jsonl")); err != nil {
		t.Fatal(err)
	}
	want := []Subagent{{ID: "z", Name: "Check files", Role: "Explore", State: "done"}, {ID: "a", Name: "Review", Role: "Review", Parent: "z", Depth: 1}}
	if rows := readAgents(t, home, "claude"); !reflect.DeepEqual(rows, want) {
		t.Fatalf("%+v", rows)
	}
	agentFile(t, record, `{"sessionId":"second","cwd":"/work/a"}`)
	if rows := readAgents(t, home, "claude"); len(rows) != 1 || rows[0].ID != "x" {
		t.Fatalf("conversation changed: %+v", rows)
	}
}

func TestSubagentsNativeIndexes(t *testing.T) {
	home := subagentHome(t)
	writeFakeProc(t, localProcRoot, 100, 1, "launcher", nil, "/work/a", nil)
	agentDB(t, filepath.Join(agylog.Dir(home), "conversation_summaries.db"), `
CREATE TABLE conversation_summaries (conversation_id TEXT, title TEXT, workspace_uris TEXT, last_modified_time TEXT, parent_conversation_id TEXT);
INSERT INTO conversation_summaries VALUES ('main-1111','private','["file:///work/a"]','',''),('child-2222','Compile','[]','','main-1111'),('leaf-3333','Build','[]','','child-2222'),('other-4444','private','[]','','other-5555');`)
	if rows := readAgents(t, home, "agy"); len(rows) != 2 || rows[0].Name != "Compile" || rows[1].Depth != 1 {
		t.Fatalf("agy: %+v", rows)
	}

	oc := agentDB(t, filepath.Join(home, ".local/share/opencode/opencode.db"), `
CREATE TABLE session (id TEXT PRIMARY KEY, parent_id TEXT, title TEXT, directory TEXT);
INSERT INTO session VALUES ('root',NULL,'private','/work/a'),('child','root','Review','/work/a'),('nested','child','Check','/work/b'),('other',NULL,'private','/work/b');`)
	if rows := readAgents(t, home, "opencode"); len(rows) != 2 || rows[0].ID != "child" || rows[1].Depth != 1 {
		t.Fatalf("opencode: %+v", rows)
	}
	if _, err := oc.Exec("INSERT INTO session VALUES ('second',NULL,'private','/work/a')"); err != nil {
		t.Fatal(err)
	}
	if list, err := LocalSubagents(t.Context(), home, "opencode", "/work/a", 100, ""); err != nil || list.Supported {
		t.Fatalf("ambiguous OpenCode parent: %+v %v", list, err)
	}
	agentFile(t, filepath.Join(localProcRoot, "100/cmdline"), "opencode\x00--session\x00root\x00")
	if rows := readAgents(t, home, "opencode"); len(rows) != 2 {
		t.Fatalf("resumed opencode: %+v", rows)
	}

	kimi := filepath.Join(home, ".kimi-code")
	agentFile(t, filepath.Join(kimi, "session_index.jsonl"), fmt.Sprintf(`{"workDir":"/work/a","sessionDir":%q}`, filepath.Join(kimi, "session_a")))
	agentFile(t, filepath.Join(kimi, "session_a/state.json"), `{"agents":{"main":{},"helper":{"type":"explore","parentAgentId":"main"},"worker":{"name":"Review","parentAgentId":"helper","lastTurnReason":"completed"},"other":{"name":"private","parentAgentId":"another"}}}`)
	if rows := readAgents(t, home, "kimi"); len(rows) != 2 || rows[0].ID != "helper" || rows[1].State != "done" {
		t.Fatalf("kimi: %+v", rows)
	}

	cursor := filepath.Join(home, ".cursor/projects/work-a/agent-transcripts/id")
	agentFile(t, filepath.Join(cursor, "id.jsonl"), "private")
	agentFile(t, filepath.Join(cursor, "subagents/child.jsonl"), "private")
	if rows := readAgents(t, home, "cursor"); len(rows) != 1 || rows[0].ID != "child" {
		t.Fatalf("cursor: %+v", rows)
	}
}

func TestSubagentsGrokFollowsChildWorktreesOnly(t *testing.T) {
	home := subagentHome(t)
	base := filepath.Join(home, "custom-grok")
	writeFakeProc(t, localProcRoot, 100, 1, "grok", []string{"GROK_HOME=" + base}, "/work/a", nil)
	bucket := filepath.Join(base, "sessions", "%2Fwork%2Fa")
	agentFile(t, filepath.Join(bucket, "main/summary.json"), `{"info":{"id":"main","cwd":"/work/a"}}`)
	agentFile(t, filepath.Join(bucket, "worker/summary.json"), `{"info":{"id":"worker","cwd":"/work/a"},"session_kind":"subagent"}`)
	agentFile(t, filepath.Join(bucket, "main/subagents/review/meta.json"), `{"subagent_id":"review","parent_session_id":"main","child_session_id":"worker","subagent_type":"code-review","description":"Review","prompt":"private","status":"completed","child_cwd":"/work/b"}`)
	agentFile(t, filepath.Join(bucket, "main/subagents/other/meta.json"), `{"subagent_id":"other","parent_session_id":"other-root","child_session_id":"private"}`)
	agentFile(t, filepath.Join(base, "sessions/%2Fwork%2Fb/worker/subagents/test/meta.json"), `{"subagent_id":"test","parent_session_id":"worker","child_session_id":"test-run","description":"Tests","status":"running"}`)
	if rows := readAgents(t, home, "grok"); len(rows) != 2 || rows[0].Role != "code-review" || rows[0].State != "done" || rows[1].Depth != 1 || rows[1].State != "working" {
		t.Fatalf("grok: %+v", rows)
	}
	agentFile(t, filepath.Join(bucket, "fork/summary.json"), `{"info":{"id":"fork","cwd":"/work/a"},"session_kind":"fork","parent_session_id":"main"}`)
	if list, err := LocalSubagents(t.Context(), home, "grok", "/work/a", 100, ""); err != nil || list.Supported {
		t.Fatalf("ambiguous Grok root: %+v %v", list, err)
	}
	agentFile(t, filepath.Join(localProcRoot, "100/cmdline"), "grok\x00--resume=main\x00")
	if rows := readAgents(t, home, "grok"); len(rows) != 2 {
		t.Fatalf("resumed Grok root: %+v", rows)
	}
}

func TestSubagentsZCodeOmitsOtherTaskTypes(t *testing.T) {
	home := subagentHome(t)
	base := filepath.Join(home, "custom-zcode")
	writeFakeProc(t, localProcRoot, 100, 1, "zcode", []string{"ZCODE_DATA_BASE_DIR=" + base}, "/work/a", nil)
	agentDB(t, filepath.Join(base, ".zcode/cli/db/db.sqlite"), `
CREATE TABLE session (id TEXT PRIMARY KEY, parent_id TEXT, title TEXT, directory TEXT, task_type TEXT, time_deleted INTEGER);
INSERT INTO session VALUES ('root',NULL,'private','/work/a','interactive',NULL),
('worker','root','Review','/work/a','subagent_child',NULL),('fork','root','private','/work/a','interactive',NULL),
('deleted','root','private','/work/a','subagent_child',123),('test','worker','Run tests','/work/b','subagent_child',NULL);`)
	if rows := readAgents(t, home, "zcode"); len(rows) != 2 || rows[0].Name != "Review" || rows[1].Depth != 1 {
		t.Fatalf("zcode: %+v", rows)
	}
}

func TestSubagentsDoNotChooseNewestConversationOrAnotherAgent(t *testing.T) {
	home := subagentHome(t)
	writeFakeProc(t, localProcRoot, 100, 1, "launcher", nil, "/work/a", nil)
	writeFakeProc(t, localProcRoot, 101, 100, "codex", nil, "/work/a", map[string]string{"4": "/other/rollout-private.jsonl"})
	dir := filepath.Join(home, ".cursor/projects/work-a/agent-transcripts")
	agentFile(t, filepath.Join(dir, "one/one.jsonl"), "")
	agentFile(t, filepath.Join(dir, "one/subagents/helper.jsonl"), "private")
	if rows := readAgents(t, home, "cursor"); len(rows) != 1 || rows[0].ID != "helper" {
		t.Fatalf("unrelated subprocess obscured Cursor: %+v", rows)
	}
	agentFile(t, filepath.Join(dir, "two/two.jsonl"), "")
	base := filepath.Join(home, ".kimi-code")
	agentFile(t, filepath.Join(base, "session_index.jsonl"), fmt.Sprintf(`{"workDir":"/work/a","sessionDir":"%s/session_one"}
{"workDir":"/work/a","sessionDir":"%s/session_two"}`, base, base))
	agentFile(t, filepath.Join(base, "session_one/state.json"), `{"agents":{"main":{},"worker":{"parentAgentId":"main"}}}`)
	agentDB(t, filepath.Join(agylog.Dir(home), "conversation_summaries.db"), `
CREATE TABLE conversation_summaries (conversation_id TEXT, title TEXT, workspace_uris TEXT, last_modified_time TEXT, parent_conversation_id TEXT);
INSERT INTO conversation_summaries VALUES ('main-1111','private','["file:///work/a"]','',''),('main-2222','private','["file:///work/a"]','',''),('leaf-1111','Review','[]','','main-1111');`)
	for _, agent := range []string{"cursor", "kimi", "agy", "unknown"} {
		if list, err := LocalSubagents(t.Context(), home, agent, "/work/a", 100, ""); err != nil || list.Supported || len(list.Agents) > 0 {
			t.Errorf("ambiguous %s parent: %+v %v", agent, list, err)
		}
	}
	agentFile(t, filepath.Join(localProcRoot, "100/cmdline"), "agy\x00--conversation\x00main-1111\x00")
	if rows := readAgents(t, home, "agy"); len(rows) != 1 || rows[0].ID != "leaf-1111" {
		t.Fatalf("resumed Antigravity: %+v", rows)
	}
	agentFile(t, filepath.Join(localProcRoot, "100/cmdline"), "kimi\x00-S\x00one\x00")
	if rows := readAgents(t, home, "kimi"); len(rows) != 1 || rows[0].ID != "worker" {
		t.Fatalf("resumed Kimi: %+v", rows)
	}
	agentFile(t, filepath.Join(localProcRoot, "100/cmdline"), "cursor-agent\x00--resume=one\x00")
	if rows := readAgents(t, home, "cursor"); len(rows) != 1 || rows[0].ID != "helper" {
		t.Fatalf("resumed Cursor: %+v", rows)
	}
}

func TestSubagentsOlderCodexSpawnIndex(t *testing.T) {
	home := subagentHome(t)
	root := agentFile(t, filepath.Join(home, "rollout-main.jsonl"), `{"type":"session_meta","payload":{"id":"main","source":"cli"}}`)
	writeFakeProc(t, localProcRoot, 100, 1, "codex", nil, "/work/a", map[string]string{"3": root})
	agentDB(t, filepath.Join(home, ".codex/state_5.sqlite"), `
CREATE TABLE thread_spawn_edges (parent_thread_id TEXT, child_thread_id TEXT, status TEXT);
INSERT INTO thread_spawn_edges VALUES ('main','child','closed'),('child','main','open');`)
	if rows := readAgents(t, home, "codex"); len(rows) != 1 || rows[0].ID != "child" || rows[0].State != "closed" {
		t.Fatalf("legacy index: %+v", rows)
	}
}

func TestSubagentsCodexTaskNameAndSelectedChildMessages(t *testing.T) {
	home := subagentHome(t)
	dir := filepath.Join(home, ".codex")
	root := agentFile(t, filepath.Join(dir, "rollout-test-root.jsonl"), `{"type":"session_meta","payload":{"id":"root","source":"cli"}}`)
	child := agentFile(t, filepath.Join(dir, "rollout-test-a.jsonl"), `{"type":"session_meta","payload":{"id":"a","agent_nickname":"Kepler","source":{"subagent":{"thread_spawn":{"parent_thread_id":"root","agent_path":"/root/xiaoli"}}}}}
{"type":"session_meta","payload":{"id":"root","source":"cli"}}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"private inherited turn"}]}}
{"type":"event_msg","payload":{"type":"thread_settings_applied","thread_id":"a"}}
{"type":"response_item","payload":{"type":"message","role":"developer","content":[{"type":"input_text","text":"private setup"}]}}
{"type":"response_item","payload":{"type":"agent_message","author":"/root/xiaoning","content":[{"type":"input_text","text":"Hello!"},{"type":"encrypted_content","text":"private"}]}}
{"type":"response_item","payload":{"type":"function_call","name":"exec_command","arguments":"private"}}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Hi!"}]}}
{"type":"event_msg","payload":{"type":"task_complete"}}
`)
	writeFakeProc(t, localProcRoot, 100, 1, "codex", nil, "/work/a", map[string]string{"1": root, "2": child})
	if rows := readAgents(t, home, "codex"); len(rows) != 1 || rows[0].Name != "xiaoli" {
		t.Fatalf("live task name: %+v", rows)
	}
	db := agentDB(t, filepath.Join(dir, "state_5.sqlite"), `
CREATE TABLE threads(id TEXT PRIMARY KEY, agent_nickname TEXT, agent_role TEXT, agent_path TEXT, rollout_path TEXT);
CREATE TABLE thread_spawn_edges(parent_thread_id TEXT, child_thread_id TEXT, status TEXT);
INSERT INTO thread_spawn_edges VALUES ('root','a','closed'),('other','outside','open');
INSERT INTO threads VALUES ('a','Kepler',null,'/root/xiaoli',null),('outside','private',null,null,null);`)
	if _, err := db.Exec("UPDATE threads SET rollout_path = ? WHERE id='a'", child); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"", "outside", "root", "../a", "a"} {
		list, err := LocalSubagents(t.Context(), home, "codex", "/work/a", 100, id)
		raw, _ := json.Marshal(list)
		if err != nil || len(list.Agents) != 1 || list.Agents[0].Name != "xiaoli" || strings.Contains(string(raw), "private") || strings.Contains(string(raw), home) {
			t.Fatalf("%q: %s %v", id, raw, err)
		}
		if id != "a" {
			if list.Conversation != nil {
				t.Fatalf("unexpected child read: %s", raw)
			}
			continue
		}
		want := []SubagentMessage{{Kind: "user", Author: "xiaoning", Text: "Hello!"}, {Kind: "agent", Text: "Hi!"}}
		if list.Conversation == nil || list.Conversation.ID != "a" || !reflect.DeepEqual(list.Conversation.Messages, want) {
			t.Fatalf("selected conversation: %s", raw)
		}
	}
	agentFile(t, child, `{"type":"session_meta","payload":{"id":"a","source":{"subagent":{"thread_spawn":{"parent_thread_id":"root"}}}}}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Initial answer"}]}}
{"type":"event_msg","payload":{"type":"thread_settings_applied","thread_id":"a"}}`)
	if list, err := LocalSubagents(t.Context(), home, "codex", "/work/a", 100, "a"); err != nil || list.Conversation == nil || len(list.Conversation.Messages) != 1 || list.Conversation.Messages[0].Text != "Initial answer" {
		t.Fatalf("lost non-forked history: %+v %v", list.Conversation, err)
	}
	agentFile(t, child, `{"type":"session_meta","payload":{"id":"a","source":{"subagent":{"thread_spawn":{"parent_thread_id":"different"}}}}}`)
	if list, err := LocalSubagents(t.Context(), home, "codex", "/work/a", 100, "a"); err != nil || list.Conversation != nil {
		t.Fatalf("accepted replaced log: %+v %v", list, err)
	}
}

func TestSubagentsOnlyReadSelectedMessages(t *testing.T) {
	home := subagentHome(t)
	for _, tc := range []struct{ agent, body string }{
		{"claude", `{"type":"assistant","isSidechain":true,"message":{"content":[{"type":"thinking","text":"private"},{"type":"text","text":"visible"}]}}`},
		{"cursor", `{"role":"assistant","message":{"content":"visible"}}`},
		{"grok", `{"role":"assistant","content":"visible"}`},
		{"kimi", `{"type":"context.append_loop_event","agentId":"main","event":{"type":"content.part","part":{"type":"text","text":"private"}}}
{"type":"context.append_loop_event","agentId":"one","event":{"type":"content.part","part":{"type":"text","text":"visible"}}}`},
		{"agy", `{"type":"PLANNER_RESPONSE","content":"visible","thinking":"private"}`},
	} {
		path := filepath.Join(home, tc.agent+".jsonl")
		if tc.agent == "agy" {
			path = filepath.Join(agylog.Dir(home), "brain/one/.system_generated/logs/transcript_full.jsonl")
		}
		agentFile(t, path, tc.body)
		view := readSubagent(t.Context(), home, tc.agent, Subagent{ID: "one", source: path})
		if view == nil || len(view.Messages) != 1 || view.Messages[0].Text != "visible" {
			t.Errorf("%s: %+v", tc.agent, view)
		}
	}
	path := filepath.Join(home, "opencode.db")
	agentDB(t, path, `
CREATE TABLE message (id TEXT, session_id TEXT, data TEXT);
CREATE TABLE part (id TEXT, session_id TEXT, message_id TEXT, time_created INTEGER, data TEXT);
INSERT INTO message VALUES ('m','one','{"role":"assistant"}'),('p','other','{"role":"user"}');
INSERT INTO part VALUES ('1','one','m',10,'{"type":"text","text":"visible"}'),
('2','one','p',11,'{"type":"text","text":"private"}'),('3','one','m',12,'{"type":"reasoning","text":"private"}');`)
	for _, agent := range []string{"opencode", "zcode"} {
		view := readSubagent(t.Context(), home, agent, Subagent{ID: "one", source: path})
		if view == nil || len(view.Messages) != 1 || view.Messages[0].Text != "visible" {
			t.Errorf("%s: %+v", agent, view)
		}
	}
}
