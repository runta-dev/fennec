package board

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// A form answered in a thread reaches the thread as one structured message
// that keeps every field's label next to the answers given.
func TestPropertyThreadFormResponseKeepsFields(t *testing.T) {
	proptest.Run(t, 12, func(t *testing.T, r *rand.Rand) {
		store := testStore(t)
		project, request := needsYouRequest(t, store, "Details?")
		var fields []FormField
		values := map[string]FormValue{}
		for i := range 1 + r.Intn(4) {
			id := fmt.Sprintf("f%d", i)
			label := proptest.Word(r, 8) + " " + proptest.Multibyte(r)
			fields = append(fields, FormField{ID: id, Label: label, Kind: "text"})
			if answer := strings.TrimSpace(proptest.Printable(r, 40)); answer != "" {
				values[id] = FormValue{Text: answer}
			}
		}
		if len(values) == 0 {
			values["f0"] = FormValue{Text: "yes"}
		}
		message, err := store.PostForm(project.ID, "Details?", MessageForm{Kind: "form", Number: request.Number, Fields: fields})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.SubmitForm(project.ID, message.ID, FormSubmission{Author: "person", Values: values}); err != nil {
			t.Fatal(err)
		}
		request, err = store.Request(project.ID, request.Number)
		if err != nil {
			t.Fatal(err)
		}
		found := 0
		for _, m := range request.Messages {
			body, ok := strings.CutPrefix(m.Body, "Form response:")
			if !ok {
				continue
			}
			found++
			var response struct {
				FormResponse
				Fields []FormField `json:"fields"`
			}
			if err := json.Unmarshal([]byte(strings.TrimSpace(body)), &response); err != nil {
				t.Fatal(err)
			}
			if len(response.Fields) != len(fields) {
				t.Fatalf("response has fields %+v, want %+v", response.Fields, fields)
			}
			for i, field := range fields {
				if response.Fields[i].ID != field.ID || response.Fields[i].Label != field.Label {
					t.Fatalf("field %d is %+v, want %+v", i, response.Fields[i], field)
				}
			}
			for id, value := range values {
				if response.Values[id].Text != value.Text {
					t.Fatalf("answer %s is %q, want %q", id, response.Values[id].Text, value.Text)
				}
			}
		}
		if found != 1 {
			t.Fatalf("thread has %d form responses", found)
		}
	})
}
