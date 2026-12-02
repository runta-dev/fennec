package board

import (
	"encoding/json"
	"testing"
)

func TestProjectChannels(t *testing.T) {
	s := Store{Home: t.TempDir()}
	p, err := s.CreateProject(Project{Name: "Nebula Run", Key: "NR", Color: "#6b7cff"})
	if err != nil {
		t.Fatal(err)
	}
	p, err = s.UpdateProject(p.ID, json.RawMessage(`{"channels":[
		{"id":"discord","kind":"discord","source":"Nebula Run · #bug-report","on":true},
		{"id":"slack","kind":"slack","on":false}]}`))
	if err != nil || len(p.Channels) != 2 || p.Channels[0].Source != "Nebula Run · #bug-report" || p.Channels[1].On {
		t.Fatal(p.Channels, err)
	}
	bad := map[string]string{
		"kind":         `{"channels":[{"id":"a","kind":"fax","on":true}]}`,
		"duplicate id": `{"channels":[{"id":"a","kind":"x"},{"id":"a","kind":"x"}]}`,
		"id":           `{"channels":[{"id":"A b","kind":"x"}]}`,
		"source":       `{"channels":[{"id":"a","kind":"x","source":"a\nb"}]}`,
	}
	for name, change := range bad {
		if _, err := s.UpdateProject(p.ID, json.RawMessage(change)); err == nil {
			t.Error(name, "accepted")
		}
	}
	// Older clients still send tags with a channel; they are ignored (FEN-326).
	p, err = s.UpdateProject(p.ID, json.RawMessage(`{"tags":[{"id":"bug","label":"Bug"}],"channels":[{"id":"x","kind":"x","tags":["bug"],"on":true}]}`))
	if err != nil || len(p.Channels) != 1 {
		t.Fatal(p.Channels, err)
	}
	data, _ := json.Marshal(p)
	if json.Valid(data) && containsKey(t, data, "tags") {
		t.Fatal(string(data))
	}
}
