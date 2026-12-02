package sensors

import (
	"context"
	"strings"
	"testing"
)

type fakeGH map[string]string

func (f fakeGH) Run(_ context.Context, args ...string) ([]byte, error) {
	return []byte(f[args[0]+" "+args[1]]), nil
}

const runs = `[{"databaseId":3,"conclusion":"failure","url":"https://github.com/o/n/actions/runs/3","workflowName":"Check","headSha":"0e9b63c89e577a81eba35d6c2810d2b7f0418832"},
{"databaseId":2,"conclusion":"success","url":"https://github.com/o/n/actions/runs/2","workflowName":"BYOC image","headSha":"0e9b63c8"},
{"databaseId":1,"conclusion":"failure","url":"https://github.com/o/n/actions/runs/1","workflowName":"Check","headSha":"073e1242"}]`

// #546: the CI sensor lists what failed in the latest completed run of
// each workflow: go tests with their package, file:line findings, and a
// failed make target with its command; a passing workflow lists nothing.
func TestCIFailures(t *testing.T) {
	log := strings.Join([]string{
		"check\tRun make check\t2026-12-01T11:15:23.6141862Z test -z \"$(gofmt -l . | grep -v '^website/demo/fixture/')\"",
		"check\tRun make check\t2026-12-01T11:15:23.8746405Z make: *** [Makefile:16: check] Error 1",
		"check\tRun make test\t2026-12-01T11:16:00.0000000Z --- FAIL: TestOperationsGolden (0.02s)",
		"check\tRun make test\t2026-12-01T11:16:00.0000000Z     --- FAIL: TestOperationsGolden/status (0.00s)",
		"check\tRun make test\t2026-12-01T11:16:00.1000000Z FAIL\tfennec/internal/cloudops\t0.412s",
		"check\tRun make test\t2026-12-01T11:16:01.0000000Z desktop/src/app/segment_slide.rs:14: move translated copy to the catalog",
	}, "\n")
	items, err := CI(context.Background(), fakeGH{"run list": runs, "run view": log}, "o/n", "main", "")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"make check: gofmt: Go files are not formatted\thttps://github.com/o/n/actions/runs/3",
		"go test fennec/internal/cloudops TestOperationsGolden\thttps://github.com/o/n/actions/runs/3",
		"desktop/src/app/segment_slide.rs:14: move translated copy to the catalog\thttps://github.com/o/n/actions/runs/3",
	}
	if strings.Join(items, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(items, "\n"), strings.Join(want, "\n"))
	}
	ok := `[{"databaseId":4,"conclusion":"success","url":"u","workflowName":"Check","headSha":"x"},{"databaseId":3,"conclusion":"failure","url":"u3","workflowName":"Check","headSha":"y"}]`
	if items, _ := CI(context.Background(), fakeGH{"run list": ok, "run view": log}, "o/n", "main", ""); len(items) != 0 {
		t.Fatalf("a passing run listed %v", items)
	}
}
