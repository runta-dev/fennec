package placement

import (
	"context"
	"time"
)

// threadWindow is how long a thread's assignment counts against its
// worker when spreading new threads.
const threadWindow = 2 * time.Hour

// DispatchThread runs when a thread's run starts on the cloud computer. The
// run's agent stays there (FEN-179); dispatch picks the worker its builds
// and tests prefer, from every worker's state, platform, CPU, memory and
// load and how many threads it already has, and records the decision. The
// session's request reference is saved first, so build-exec can name the
// request even before the survey ends.
func DispatchThread(ctx context.Context, home, macDevice, session, ref string, sample Sampler) Record {
	now := time.Now()
	Prune(home, now)
	_ = SaveAssignment(home, Assignment{Session: session, Ref: ref, At: now})
	cloud, workers := Survey(ctx, home, macDevice, sample)
	threads := recentAssignments(home, threadWindow, now)
	for i := range workers {
		workers[i].Active += threads[workers[i].Alias]
	}
	record := Record{At: now, Kind: "thread", Session: session, Ref: ref, Destination: Cloud, Reason: ReasonThreadNoWorker, Cloud: cloud, Workers: Rank(workers, "")}
	if w := AssignThread(workers); w.Alias != "" {
		record.Destination, record.Name, record.Reason = w.Alias, w.Name, ReasonThreadAssigned
		_ = SaveAssignment(home, Assignment{Session: session, Ref: ref, Worker: w.Alias, Name: w.Name, At: now})
	}
	_ = Append(home, record)
	return record
}
