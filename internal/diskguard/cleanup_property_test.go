package diskguard

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"fennec/internal/proptest"
)

func diskguardLetters(r *rand.Rand, minLen, maxLen int) string {
	b := make([]byte, minLen+r.Intn(maxLen-minLen+1))
	for i := range b {
		b[i] = byte('a' + r.Intn(26))
	}
	return string(b)
}

func diskguardAge(r *rand.Rand) time.Duration {
	switch r.Intn(3) {
	case 0:
		return time.Duration(r.Int63n(int64(30 * time.Minute)))
	case 1:
		return 30*time.Minute + time.Duration(r.Int63n(int64(3*time.Hour)))
	default:
		return 3*time.Hour + time.Duration(r.Int63n(int64(60*time.Hour)))
	}
}

// diskguardFile writes a sparse file of size bytes and dates it and every
// directory between it and root at mod.
func diskguardFile(t *testing.T, root, path string, size int64, mod time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, size); err != nil {
		t.Fatal(err)
	}
	for p := path; ; p = filepath.Dir(p) {
		if err := os.Chtimes(p, mod, mod); err != nil {
			t.Fatal(err)
		}
		if p == root || len(p) <= len(root) {
			return
		}
	}
}

func diskguardExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// The shared Cargo target is never trimmed while cargo runs or while it is
// open, finished build outputs younger than the recent-build guard survive,
// incremental sessions go under pressure whatever their age, and anything
// older than the guard is kept only while the target fits its cap.
func TestPropertyCargoTrimSparesLiveBuilds(t *testing.T) {
	proptest.Run(t, 25, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		now := time.Now()
		target := filepath.Join(home, ".cache", "cargo-target")
		type candidate struct {
			path        string
			incremental bool
			age         time.Duration
			size        int64
		}
		var candidates []candidate
		for range 1 + r.Intn(8) {
			profile := proptest.Pick(r, "debug", "release")
			c := candidate{incremental: r.Intn(2) == 0, age: diskguardAge(r)}
			if c.incremental {
				c.path = filepath.Join(target, profile, "incremental", diskguardLetters(r, 3, 10)+"-"+proptest.Word(r, 6))
			} else {
				c.path = filepath.Join(target, profile, "build", diskguardLetters(r, 3, 10), proptest.Word(r, 8))
			}
			if diskguardExists(c.path) {
				continue
			}
			for i := range 1 + r.Intn(2) {
				size := int64(64+r.Intn(900)) * 1024
				diskguardFile(t, c.path, filepath.Join(c.path, fmt.Sprintf("part%d", i)), size, now.Add(-c.age))
				c.size += size
			}
			candidates = append(candidates, c)
		}
		rlib, rlibSize := filepath.Join(target, "debug", "deps", "libfixture.rlib"), int64(r.Intn(400))*1024
		diskguardFile(t, target, rlib, rlibSize, now.Add(-time.Hour))
		pressure, cargoRunning, open := r.Intn(2) == 0, r.Intn(5) == 0, r.Intn(5) == 0
		var active []string
		if open {
			active = []string{proptest.Pick(r, target, filepath.Join(target, "debug"))}
		}
		capMB := int64(1 + r.Intn(3))
		cfg := Config{
			Home: home, Now: func() time.Time { return now }, CargoTargetCapMB: capMB, CargoTargetPressureCapMB: capMB,
			ProcRunning: func(names ...string) bool { return cargoRunning },
		}
		TrimCargoTargets(context.Background(), cfg, active, pressure)
		buildMaxAge := 24 * time.Hour
		if pressure {
			buildMaxAge = 2 * time.Hour
		}
		var remaining int64
		if diskguardExists(rlib) {
			remaining += rlibSize
		}
		for _, c := range candidates {
			if diskguardExists(c.path) {
				remaining += c.size
			}
		}
		over := remaining > capMB*1024*1024
		for _, c := range candidates {
			kept := diskguardExists(c.path)
			rel := strings.TrimPrefix(c.path, target)
			switch {
			case cargoRunning || open:
				if !kept {
					t.Fatalf("cargoRunning=%v open=%v: removed %s", cargoRunning, open, rel)
				}
			case !c.incremental && c.age < recentBuildGuard:
				if !kept {
					t.Fatalf("pressure=%v: removed build output %s only %s old", pressure, rel, c.age)
				}
			case c.incremental && pressure:
				if kept {
					t.Fatalf("under pressure kept incremental session %s (%s old)", rel, c.age)
				}
			case c.incremental && c.age < recentBuildGuard:
				if !kept {
					t.Fatalf("removed incremental session %s only %s old without pressure", rel, c.age)
				}
			case c.incremental && c.age >= 12*time.Hour:
				if kept {
					t.Fatalf("kept incremental session %s %s old", rel, c.age)
				}
			case !c.incremental && c.age >= buildMaxAge:
				if kept {
					t.Fatalf("pressure=%v: kept build output %s %s old", pressure, rel, c.age)
				}
			case kept && over:
				t.Fatalf("pressure=%v: target is over its %d MB cap yet kept %s (%s old)", pressure, capMB, rel, c.age)
			}
		}
	})
}

// Go build caches, the user's own, other accounts' shared ones and per-thread
// ones, are trimmed as one budget, oldest first: README files and cache roots
// stay, nothing recent or in a held cache goes, idle custom build caches are
// emptied, and old files remain only while everything fits the cap.
func TestPropertyGoCacheTrimKeepsOneBudget(t *testing.T) {
	proptest.Run(t, 25, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		now := time.Now()
		old := now.Add(-200 * time.Hour)
		type root struct {
			dir    string
			custom bool
			held   bool
		}
		type file struct {
			path   string
			root   *root
			age    time.Duration
			size   int64
			custom bool
		}
		roots := []*root{{dir: filepath.Join(home, ".cache", "go-build")}}
		var shared []string
		for range r.Intn(3) {
			dir := filepath.Join(t.TempDir(), "fennec-ci", ".cache", "go-build")
			shared = append(shared, dir)
			roots = append(roots, &root{dir: dir})
		}
		for range r.Intn(3) {
			roots = append(roots, &root{dir: filepath.Join(home, ".cache", "fen-"+diskguardLetters(r, 3, 8), proptest.Word(r, 6), "go-build"), custom: true})
		}
		var files []file
		for _, rt := range roots {
			if diskguardExists(rt.dir) {
				continue
			}
			readme := filepath.Join(rt.dir, "README")
			if err := os.MkdirAll(rt.dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(readme, []byte(goCacheReadmePrefix+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			newest := 1000 * time.Hour
			for range r.Intn(7) {
				f := file{path: filepath.Join(rt.dir, fmt.Sprintf("%02x", r.Intn(256)), proptest.Word(r, 12)+"-a"), root: rt, age: diskguardAge(r), size: int64(64+r.Intn(900)) * 1024, custom: rt.custom}
				if diskguardExists(f.path) {
					continue
				}
				diskguardFile(t, rt.dir, f.path, f.size, now.Add(-f.age))
				newest = min(newest, f.age)
				files = append(files, f)
			}
			if err := os.Chtimes(readme, old, old); err != nil {
				t.Fatal(err)
			}
			if err := filepath.WalkDir(rt.dir, func(p string, d os.DirEntry, err error) error {
				if err != nil || !d.IsDir() {
					return err
				}
				return os.Chtimes(p, old, old)
			}); err != nil {
				t.Fatal(err)
			}
			rt.held = rt.custom && newest < recentBuildGuard
		}
		var active []string
		for _, rt := range roots {
			if r.Intn(5) == 0 {
				active = append(active, proptest.Pick(r, rt.dir, filepath.Join(rt.dir, "ab")))
				rt.held = true
			}
		}
		pressure, goRunning := r.Intn(2) == 0, r.Intn(6) == 0
		capMB := int64(1 + r.Intn(3))
		cfg := Config{
			Home: home, Now: func() time.Time { return now }, GoCacheCapMB: capMB, GoCachePressureCapMB: capMB, SharedGoCaches: shared,
			ProcRunning: func(names ...string) bool { return goRunning },
		}
		TrimGoCache(context.Background(), cfg, active, pressure)
		maxAge := 24 * time.Hour
		if pressure {
			maxAge = 6 * time.Hour
		}
		for _, rt := range roots {
			if !diskguardExists(filepath.Join(rt.dir, "README")) {
				t.Fatalf("removed the README of %s", rt.dir)
			}
		}
		var remaining int64
		var removedBudget, keptBudget []file
		for _, f := range files {
			if diskguardExists(f.path) {
				remaining += f.size
			}
		}
		over := remaining > capMB*1024*1024
		for _, f := range files {
			kept := diskguardExists(f.path)
			protected := goRunning || f.root.held || f.age < recentBuildGuard
			switch {
			case protected && !kept:
				t.Fatalf("goRunning=%v held=%v: removed %s only %s old", goRunning, f.root.held, f.path, f.age)
			case protected:
			case f.custom && kept:
				t.Fatalf("kept %s in an idle custom build cache (%s old)", f.path, f.age)
			case f.age >= maxAge && kept:
				t.Fatalf("pressure=%v: kept %s %s old", pressure, f.path, f.age)
			case kept && over:
				t.Fatalf("caches are over the %d MB budget yet kept %s (%s old)", capMB, f.path, f.age)
			case !f.custom && kept:
				keptBudget = append(keptBudget, f)
			case !f.custom:
				removedBudget = append(removedBudget, f)
			}
		}
		sort.Slice(removedBudget, func(i, j int) bool { return removedBudget[i].age < removedBudget[j].age })
		for _, k := range keptBudget {
			if len(removedBudget) > 0 && removedBudget[0].age < k.age {
				t.Fatalf("removed %s (%s old) but kept the older %s (%s old)", removedBudget[0].path, removedBudget[0].age, k.path, k.age)
			}
		}
	})
}

// With no BYOC test running, exactly the BYOC test containers and dangling
// volumes created at least orphanTestAge ago are removed, other objects are
// never touched, and nothing is removed while a byoc test runs.
func TestPropertyOrphanByocTestObjectsAreReclaimed(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	proptest.Run(t, 300, func(t *testing.T, r *rand.Rand) {
		now := time.Date(2026, 12, 4, 3, 0, 0, 0, time.UTC)
		type object struct {
			name    string
			created string
			orphan  bool
		}
		gen := func(volume bool) []object {
			var out []object
			seen := map[string]bool{}
			for range r.Intn(6) {
				name := proptest.Pick(r, "fennec-byoc-test-", "fennec-byoc-e2e-", "fennec-byoc-prod-", "supabase_db_", "fennec-byoc-") + proptest.Word(r, 8)
				if seen[name] {
					continue
				}
				seen[name] = true
				created := now.Add(-time.Duration(r.Int63n(int64(12 * time.Hour)))).Truncate(time.Second)
				age := now.Sub(created)
				text := created.Format("2006-01-02 15:04:05 -0700 MST")
				if volume {
					text = created.Format(time.RFC3339)
				}
				known := r.Intn(6) != 0
				if !known {
					text = proptest.Pick(r, "", "yesterday", "N/A")
				}
				test := strings.HasPrefix(name, "fennec-byoc-test-") || strings.HasPrefix(name, "fennec-byoc-e2e-")
				out = append(out, object{name: name, created: text, orphan: test && known && age >= orphanTestAge})
			}
			return out
		}
		containers, volumes := gen(false), gen(true)
		testRunning := r.Intn(4) == 0
		var calls []string
		cfg := Config{
			Now:         func() time.Time { return now },
			ProcRunning: func(names ...string) bool { return testRunning && len(names) == 1 && names[0] == "byoc.test" },
			RunCmd: func(ctx context.Context, name string, args ...string) (string, error) {
				call := strings.Join(args, " ")
				calls = append(calls, call)
				var lines []string
				switch {
				case strings.HasPrefix(call, "ps -a --filter name=fennec-byoc-"):
					for _, c := range containers {
						if strings.Contains(c.name, "fennec-byoc-") {
							lines = append(lines, c.name+"\t"+c.created)
						}
					}
				case strings.HasPrefix(call, "volume ls"):
					for _, v := range volumes {
						lines = append(lines, v.name)
					}
				case strings.HasPrefix(call, "volume inspect"):
					for _, v := range volumes {
						if strings.Contains(" "+call+" ", " "+v.name+" ") {
							lines = append(lines, v.name+"\t"+v.created)
						}
					}
				}
				return strings.Join(lines, "\n"), nil
			},
		}
		res := CleanDocker(context.Background(), cfg, r.Intn(2) == 0)
		removed := map[string]bool{}
		for _, call := range calls {
			if name, ok := strings.CutPrefix(call, "rm -f "); ok {
				removed["c:"+name] = true
			}
			if name, ok := strings.CutPrefix(call, "volume rm "); ok {
				removed["v:"+name] = true
			}
		}
		want := 0
		for _, group := range []struct {
			kind    string
			objects []object
		}{{"c:", containers}, {"v:", volumes}} {
			for _, o := range group.objects {
				orphan := o.orphan && !testRunning
				if orphan {
					want++
				}
				if removed[group.kind+o.name] != orphan {
					t.Fatalf("testRunning=%v: %s%s (created %q) removed=%v, want %v; calls %q", testRunning, group.kind, o.name, o.created, removed[group.kind+o.name], orphan, calls)
				}
			}
		}
		if len(removed) != want || res.Removed != want {
			t.Fatalf("removed %d objects (%d counted), want %d; calls %q", len(removed), res.Removed, want, calls)
		}
	})
}
