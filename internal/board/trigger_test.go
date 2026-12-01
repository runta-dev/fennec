package board

import (
	"strings"
	"testing"
)

// FEN-458: the detail page shows a script trigger's command and files.
func TestScriptFaceShowsRunAndFiles(t *testing.T) {
	got := scriptFace(WatchSource{Kind: WatchScript, Run: "python3 b.py", Files: map[string]string{"b.py": "print(1)\n", "a.txt": "x"}})
	if got != "$ python3 b.py\n\n# a.txt\nx\n\n# b.py\nprint(1)" {
		t.Fatalf("%q", got)
	}
	long := scriptFace(WatchSource{Kind: WatchScript, Files: map[string]string{"w.sh": "#!/bin/sh\n" + strings.Repeat("\u4e2d", scriptFaceMax)}})
	if len(long) > scriptFaceMax+8 || !strings.HasSuffix(long, "\n…") || !strings.HasPrefix(long, "# w.sh\n#!/bin/sh") {
		t.Fatalf("cut: %d %q", len(long), long[len(long)-10:])
	}
}

func TestScriptDeclarationRules(t *testing.T) {
	ok := Watcher{Name: "x", Title: "X", Watch: WatchSource{Kind: WatchScript, Files: map[string]string{"w.py": "#!/usr/bin/env python3\nprint(1)"}}}
	if err := ok.Normalize(); err != nil || ok.Wake.On != WakeFire || ok.Every != 0 {
		t.Fatalf("%v %+v", err, ok)
	}
	for _, src := range []WatchSource{
		{Kind: WatchScript},
		{Kind: WatchScript, Files: map[string]string{"w.py": "print(1)"}},
		{Kind: WatchScript, Files: map[string]string{"a": "#!/bin/sh", "b": "#!/bin/sh"}},
		{Kind: WatchScript, Run: "x", Files: map[string]string{"../a": "x"}},
		{Kind: WatchScript, Run: "x", Files: map[string]string{".env": "x"}},
		{Kind: WatchScript, Run: "x", Files: map[string]string{"big": strings.Repeat("x", scriptMaxBytes+1)}},
	} {
		w := Watcher{Name: "x", Title: "X", Watch: src}
		if err := w.Normalize(); err == nil {
			t.Errorf("accepted %+v", src)
		}
	}
	fix := Watcher{Name: "x", Title: "X", Watch: WatchSource{Kind: WatchScript, Run: "echo FIRE"}, Fix: &FixRule{Title: "Fix it"}}
	if err := fix.Normalize(); err != nil {
		t.Fatalf("a script can be a standing fix: %v", err)
	}
}
