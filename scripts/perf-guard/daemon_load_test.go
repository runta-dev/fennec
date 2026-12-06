package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDaemonLoadTableComparesRoundMedians(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a, b := "aaaaaaaa11111111", "bbbbbbbb22222222"
	write("aaaaaaaa-r1.json", `{"idle":{"daemon_calls_n":10,"board_requests_n":4,"daemon_cpu_pct":1,"board_cpu_pct":2},"send":{"daemon_calls_n":20},"send_seen_by_heads_ms":100}`)
	write("aaaaaaaa-r2.json", `{"idle":{"daemon_calls_n":30,"board_requests_n":4,"daemon_cpu_pct":3,"board_cpu_pct":2},"send":{"daemon_calls_n":20},"send_seen_by_heads_ms":null}`)
	write("bbbbbbbb-r1.json", `{"idle":{"daemon_calls_n":10,"board_requests_n":2,"daemon_cpu_pct":1,"board_cpu_pct":1},"send":{"daemon_calls_n":10}}`)
	write("bbbbbbbb-r2.json", `{"idle":{"daemon_calls_n":10,"board_requests_n":2,"daemon_cpu_pct":1,"board_cpu_pct":1},"send":{"daemon_calls_n":10}}`)
	table, err := daemonLoadTable(dir, 2, a, b)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"| metric | aaaaaaaa | bbbbbbbb | change |",
		"| idle: daemon calls | 20.000 | 10.000 | -50.0% |",
		"| idle: board requests | 4.000 | 2.000 | -50.0% |",
		"| send: daemon calls | 20.000 | 10.000 | -50.0% |",
		"| send: board requests | 0.000 | 0.000 | n/a |",
		"| send seen by the heads loop, ms | 100.0 | n/a | |",
	} {
		if !strings.Contains(table, want+"\n") {
			t.Errorf("missing %q in\n%s", want, table)
		}
	}
}
