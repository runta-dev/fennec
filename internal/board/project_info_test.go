package board

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const pngIcon = "data:image/png;base64,iVBORw0KGgo="

func TestAgentKeepsItsProjectDescriptionAndIcon(t *testing.T) {
	s := testStore(t)
	p, _ := s.CreateProject(Project{Name: "Delivery"})
	r, _ := s.CreateRequest(p.ID, "me", "Ship it", "", "")
	s.Claim(p.ID, r.Number, "calm-fox", "claude")
	r, _ = s.Request(p.ID, r.Number)

	prompt := RunPrompt(p, r, "fennec-terminal queue")
	for _, want := range []string{"no description and no icon yet", "fennec-terminal queue describe " + p.ID + " 1 claude calm-fox", "fennec-terminal queue icon " + p.ID + " 1 claude calm-fox <file.svg>", "linearGradient", p.Color} {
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
	RenderIcon = func(path string) (string, error) { return pngIcon, nil }
	out.Reset()
	if err := AgentCommand(s.Home, []string{"icon", p.ID, "1", "claude", "calm-fox", "/tmp/delivery.svg"}, nil, &out); err != nil {
		t.Fatal(err)
	}
	p, _ = s.Project(p.ID)
	if p.Icon != pngIcon || p.Description != "Parcel tracking for the courier app." {
		t.Fatalf("%+v", p)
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
	p, _ := s.CreateProject(Project{Name: "Delivery", Description: "Owner's words"})
	r, _ := s.CreateRequest(p.ID, "me", "Ship it", "", "")
	s.Claim(p.ID, r.Number, "calm-fox", "claude")
	text := "Something else"
	if _, err := s.SetProjectInfo(p.ID, 1, "other-run", "claude", &text, nil); !errors.Is(err, ErrConflict) {
		t.Fatalf("another run: %v", err)
	}
	empty, long := " \n", strings.Repeat("x", maxDescription+1)
	for _, d := range []*string{&empty, &long} {
		if _, err := s.SetProjectInfo(p.ID, 1, "calm-fox", "claude", d, nil); !errors.Is(err, ErrInvalid) {
			t.Fatalf("description %q: %v", *d, err)
		}
	}
	svg := "data:image/svg+xml;base64,PHN2Zz4="
	if _, err := s.SetProjectInfo(p.ID, 1, "calm-fox", "claude", nil, &svg); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unrendered svg: %v", err)
	}
	if got, _ := s.Project(p.ID); got.Description != "Owner's words" || got.Icon != "" {
		t.Fatalf("%+v", got)
	}
	if _, err := IconFromFile("/tmp/icon.png"); err == nil {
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
	p, _ := s.CreateProject(Project{Name: "Delivery"})
	s.CreateRequest(p.ID, "me", "Ship it", "", "")
	s.Claim(p.ID, 1, "calm-fox", "claude")
	post := func(body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodPost, "http://board.fennec/v1/projects/"+p.ID+"/requests/1/project", strings.NewReader(body)))
		return w
	}
	if w := post(`{"agent":"claude","session":"calm-fox","description":"Parcel tracking.","icon":"` + pngIcon + `"}`); w.Code != http.StatusOK {
		t.Fatal(w.Code, w.Body.String())
	}
	if got, _ := s.Project(p.ID); got.Description != "Parcel tracking." || got.Icon != pngIcon {
		t.Fatalf("%+v", got)
	}
	if w := post(`{"agent":"claude","session":"old-run","description":"x"}`); w.Code == http.StatusOK {
		t.Fatal("another run changed the project")
	}
}
