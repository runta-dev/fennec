package board

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const pngIcon = "data:image/png;base64,iVBORw0KGgo="

func TestAgentKeepsItsProjectDescriptionAndIcon(t *testing.T) {
	s := testStore(t)
	s.RunID = RunIDs("calm-fox")
	p, _ := s.CreateProject(Project{Name: "Delivery"})
	r, _ := s.CreateRequest(p.ID, "me", "Ship it", "")
	r, _ = s.Request(p.ID, r.Number)

	prompt := RunPrompt(p, r, "fennec-terminal queue")
	for _, want := range []string{"no description and no icon yet", "fennec-terminal queue describe " + p.ID + " 1 claude calm-fox", "fennec-terminal queue icon " + p.ID + " 1 claude calm-fox <file.svg> <colour>", `viewBox="0 0 24 24"`, "stroke=\"currentColor\"", "indigo", DefaultIconColor(p.ID)} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt lacks %q:\n%s", want, prompt)
		}
	}

	var out bytes.Buffer
	if err := AgentCommand(s.Home, []string{"describe", p.ID, "1", "claude", "calm-fox"}, strings.NewReader("  Parcel tracking for the courier app.\n"), &out); err != nil {
		t.Fatal(err)
	}
	var info ProjectInfo
	if json.Unmarshal(out.Bytes(), &info) != nil || info.Description != "Parcel tracking for the courier app." || info.HasIcon {
		t.Fatal(out.String())
	}

	saved := RenderIcon
	defer func() { RenderIcon = saved }()
	var drawn []string
	RenderIcon = func(svg []byte) (string, error) { drawn = append(drawn, string(svg)); return pngIcon, nil }
	glyph := filepath.Join(t.TempDir(), "delivery.svg")
	os.WriteFile(glyph, []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><rect x="3" y="7" width="18" height="12" rx="2"/><path d="M3 11h18"/></svg>`), 0o600)
	out.Reset()
	if err := AgentCommand(s.Home, []string{"icon", p.ID, "1", "claude", "calm-fox", glyph, "teal"}, nil, &out); err != nil {
		t.Fatal(err)
	}
	p, _ = s.Project(p.ID)
	if p.Icon != pngIcon || p.IconDark != pngIcon || p.Description != "Parcel tracking for the courier app." {
		t.Fatalf("%+v", p)
	}
	// Fennec drew both versions: the teal tints, our stroke, the glyph's shapes.
	if len(drawn) != 2 || !strings.Contains(drawn[0], `fill="#d1f3f2"`) || !strings.Contains(drawn[1], `fill="#0a3535"`) ||
		!strings.Contains(drawn[0], `stroke-width="1.6"`) || strings.Contains(drawn[0], `stroke-width="2"`) || !strings.Contains(drawn[0], `<path d="M3 11h18"/>`) {
		t.Fatalf("%q", drawn)
	}
	for _, bad := range []string{"crimson"} {
		if err := AgentCommand(s.Home, []string{"icon", p.ID, "1", "claude", "calm-fox", glyph, bad}, nil, &out); err == nil {
			t.Fatalf("colour %q accepted", bad)
		}
	}
	filled := filepath.Join(t.TempDir(), "filled.svg")
	os.WriteFile(filled, []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><rect width="24" height="24" fill="#f00"/></svg>`), 0o600)
	if err := AgentCommand(s.Home, []string{"icon", p.ID, "1", "claude", "calm-fox", filled}, nil, &out); err == nil {
		t.Fatal("a filled glyph was accepted")
	}
	if note := projectInfoNote(p, r, "fen queue"); strings.Contains(note, "yet") || !strings.Contains(note, "fen queue project "+p.ID) {
		t.Fatal(note)
	}

	out.Reset()
	if err := AgentCommand(s.Home, []string{"project", p.ID}, nil, &out); err != nil || !strings.Contains(out.String(), `"has_icon":true`) || !strings.Contains(out.String(), "icon_style") {
		t.Fatal(err, out.String())
	}
}

func TestProjectInfoNeedsTheRunAndAValidValue(t *testing.T) {
	s := testStore(t)
	s.RunID = RunIDs("calm-fox")
	p, _ := s.CreateProject(Project{Name: "Delivery", Description: "Owner's words"})
	s.CreateRequest(p.ID, "me", "Ship it", "")
	text := "Something else"
	if _, err := s.SetProjectInfo(p.ID, 1, "other-run", "claude", &text, nil, nil); !errors.Is(err, ErrConflict) {
		t.Fatalf("another run: %v", err)
	}
	empty, long := " \n", strings.Repeat("x", maxDescription+1)
	for _, d := range []*string{&empty, &long} {
		if _, err := s.SetProjectInfo(p.ID, 1, "calm-fox", "claude", d, nil, nil); !errors.Is(err, ErrInvalid) {
			t.Fatalf("description %q: %v", *d, err)
		}
	}
	svg := "data:image/svg+xml;base64,PHN2Zz4="
	if _, err := s.SetProjectInfo(p.ID, 1, "calm-fox", "claude", nil, &svg, nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unrendered svg: %v", err)
	}
	if got, _ := s.Project(p.ID); got.Description != "Owner's words" || got.Icon != "" {
		t.Fatalf("%+v", got)
	}
	if _, _, err := IconFromFile("/tmp/icon.png", "red"); err == nil {
		t.Fatal("accepted a png path")
	}
}

func TestStarterProjectNeedsNoIcon(t *testing.T) {
	p := Project{ID: StarterProjectID, Key: "TASK", Description: "Send what you need here."}
	if note := projectInfoNote(p, Request{Number: 1}, "fen queue"); strings.Contains(note, "yet") {
		t.Fatal(note)
	}
}

func TestProjectInfoOverHTTP(t *testing.T) {
	s := testStore(t)
	s.RunID = RunIDs("calm-fox")
	p, _ := s.CreateProject(Project{Name: "Delivery"})
	s.CreateRequest(p.ID, "me", "Ship it", "")
	post := func(body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodPost, "http://board.fennec/v1/projects/"+p.ID+"/requests/1/project", strings.NewReader(body)))
		return w
	}
	if w := post(`{"agent":"claude","session":"calm-fox","description":"Parcel tracking.","icon":"` + pngIcon + `"}`); w.Code != http.StatusOK {
		t.Fatal(w.Code, w.Body.String())
	}
	if got, _ := s.Project(p.ID); got.Description != "Parcel tracking." || got.Icon != pngIcon || got.IconDark != "" {
		t.Fatalf("%+v", got)
	}
	if w := post(`{"agent":"claude","session":"calm-fox","icon":"` + pngIcon + `","icon_dark":"` + pngIcon + `"}`); w.Code != http.StatusOK {
		t.Fatal(w.Code, w.Body.String())
	}
	if got, _ := s.Project(p.ID); got.IconDark != pngIcon {
		t.Fatalf("%+v", got)
	}
	// The owner's upload in Settings replaces both versions.
	if got, err := s.UpdateProject(p.ID, json.RawMessage(`{"icon":"`+pngIcon+`"}`)); err != nil || got.IconDark != "" {
		t.Fatalf("%+v %v", got, err)
	}
	if w := post(`{"agent":"claude","session":"old-run","description":"x"}`); w.Code == http.StatusOK {
		t.Fatal("another run changed the project")
	}
}
