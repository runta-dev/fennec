package board

import (
	"encoding/json"
	"fmt"
	"net/mail"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type FormOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type FormField struct {
	ID       string       `json:"id"`
	Label    string       `json:"label"`
	Kind     string       `json:"kind"`
	Required bool         `json:"required,omitempty"`
	Options  []FormOption `json:"options,omitempty"`
	Other    bool         `json:"other,omitempty"`
	Format   string       `json:"format,omitempty"`
}

type FormValue struct {
	Text      string   `json:"text,omitempty"`
	Picks     []string `json:"picks,omitempty"`
	Other     string   `json:"other,omitempty"`
	SecretRef string   `json:"secret_ref,omitempty"`
}

type FormResponse struct {
	Values map[string]FormValue `json:"values,omitempty"`
	Action string               `json:"action,omitempty"`
	By     string               `json:"by"`
	At     time.Time            `json:"at"`
}

type MessageForm struct {
	Kind     string        `json:"kind"`
	Fields   []FormField   `json:"fields,omitempty"`
	Stepwise bool          `json:"stepwise,omitempty"`
	Number   int           `json:"number,omitempty"`
	Session  string        `json:"session,omitempty"`
	State    string        `json:"state"`
	Response *FormResponse `json:"response,omitempty"`
}

type FormSubmission struct {
	Values  map[string]FormValue `json:"values"`
	Secrets map[string]string    `json:"secrets,omitempty"`
	Action  string               `json:"action,omitempty"`
	Author  string               `json:"author"`
}

var formID = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_-]{0,63}$`)

func (form MessageForm) validate() error {
	if form.Kind != "form" && form.Kind != "decision" && form.Kind != "task" {
		return fmt.Errorf("%w: form kind", ErrInvalid)
	}
	if form.Kind != "form" {
		if len(form.Fields) != 0 || form.Stepwise {
			return ErrInvalid
		}
		return nil
	}
	if len(form.Fields) == 0 || len(form.Fields) > 24 {
		return ErrInvalid
	}
	ids := map[string]bool{}
	for _, field := range form.Fields {
		if !formID.MatchString(field.ID) || ids[field.ID] || !validText(field.Label, 300) {
			return ErrInvalid
		}
		ids[field.ID] = true
		switch field.Kind {
		case "single", "multi":
			if len(field.Options) < 1 || len(field.Options) > 26 || field.Format != "" {
				return ErrInvalid
			}
			options := map[string]bool{}
			for _, option := range field.Options {
				if !formID.MatchString(option.ID) || options[option.ID] || !validText(option.Label, 300) {
					return ErrInvalid
				}
				options[option.ID] = true
			}
		case "text", "password":
			if len(field.Options) != 0 || field.Other {
				return ErrInvalid
			}
			if field.Format != "" && (field.Kind == "password" || field.Format != "email" && field.Format != "url" && field.Format != "number") {
				return ErrInvalid
			}
		default:
			return ErrInvalid
		}
	}
	return nil
}

func (s Store) PostForm(project, question string, form MessageForm) (MainMessage, error) {
	if _, err := s.Project(project); err != nil {
		return MainMessage{}, err
	}
	if !validText(strings.TrimSpace(question), 2000) {
		return MainMessage{}, ErrInvalid
	}
	if err := form.validate(); err != nil {
		return MainMessage{}, err
	}
	if form.Number != 0 {
		request, err := s.Request(project, form.Number)
		if err != nil {
			return MainMessage{}, err
		}
		if request.Status == Done || form.Session != "" && form.Session != request.Session {
			return MainMessage{}, ErrConflict
		}
		form.Session = request.Session
	}
	form.State, form.Response = "pending", nil
	var out MainMessage
	_, err := s.changeMain(project, func(channel *MainChannel) error {
		out = MainMessage{ID: channel.Next, Author: "owner", Agent: true, Body: strings.TrimSpace(question), At: s.now(), Form: &form}
		channel.Next++
		channel.Messages = append(channel.Messages, out)
		return nil
	})
	return out, err
}

func validateFormSubmission(form MessageForm, in FormSubmission) (map[string]FormValue, error) {
	if !validText(in.Author, 80) {
		return nil, ErrInvalid
	}
	if form.Kind != "form" {
		if len(in.Values) != 0 || len(in.Secrets) != 0 {
			return nil, ErrInvalid
		}
		if form.Kind == "decision" && (in.Action == "approve" || in.Action == "decline") || form.Kind == "task" && (in.Action == "done" || in.Action == "cannot") {
			return nil, nil
		}
		return nil, ErrInvalid
	}
	if in.Action != "" {
		return nil, ErrInvalid
	}
	fields := map[string]FormField{}
	for _, field := range form.Fields {
		fields[field.ID] = field
	}
	for id := range in.Values {
		if _, ok := fields[id]; !ok {
			return nil, ErrInvalid
		}
	}
	for id := range in.Secrets {
		if fields[id].Kind != "password" {
			return nil, ErrInvalid
		}
	}
	values := map[string]FormValue{}
	for _, field := range form.Fields {
		value := in.Values[field.ID]
		bad := func() (map[string]FormValue, error) { return nil, fmt.Errorf("%w: field %s", ErrInvalid, field.ID) }
		if value.SecretRef != "" || len(value.Text) > 4096 || len(value.Other) > 4096 {
			return bad()
		}
		if field.Kind == "password" {
			if value.Text != "" || len(value.Picks) != 0 || value.Other != "" || len(in.Secrets[field.ID]) > 16384 || field.Required && in.Secrets[field.ID] == "" {
				return bad()
			}
			continue
		}
		if field.Kind == "single" || field.Kind == "multi" {
			if value.Text != "" || value.Other != "" && !field.Other || field.Kind == "single" && len(value.Picks)+boolInt(value.Other != "") > 1 {
				return bad()
			}
			seen := map[string]bool{}
			for _, pick := range value.Picks {
				valid := false
				for _, option := range field.Options {
					if option.ID == pick {
						valid = true
					}
				}
				if !valid || seen[pick] {
					return bad()
				}
				seen[pick] = true
			}
			if field.Required && len(value.Picks) == 0 && strings.TrimSpace(value.Other) == "" {
				return bad()
			}
		} else {
			if len(value.Picks) != 0 || value.Other != "" {
				return bad()
			}
			value.Text = strings.TrimSpace(value.Text)
			if field.Required && value.Text == "" {
				return bad()
			}
			if value.Text != "" {
				switch field.Format {
				case "email":
					address, err := mail.ParseAddress(value.Text)
					if err != nil || address.Address != value.Text {
						return bad()
					}
				case "url":
					parsed, err := url.Parse(value.Text)
					if err != nil || parsed.Host == "" || parsed.Scheme != "https" && parsed.Scheme != "http" {
						return bad()
					}
				case "number":
					if !regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`).MatchString(value.Text) {
						return bad()
					}
				}
			}
		}
		values[field.ID] = value
	}
	return values, nil
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func (s Store) SubmitForm(project string, id int, in FormSubmission) (MainMessage, error) {
	var out MainMessage
	_, err := s.changeMain(project, func(channel *MainChannel) error {
		for index := range channel.Messages {
			message := &channel.Messages[index]
			if message.ID != id || message.Form == nil {
				continue
			}
			form := *message.Form
			if form.State != "pending" {
				return ErrDecided
			}
			values, err := validateFormSubmission(form, in)
			if err != nil {
				return err
			}
			if form.Number != 0 {
				request, err := s.Request(project, form.Number)
				if err != nil {
					return err
				}
				if request.Status == Done || request.Session != form.Session {
					return ErrConflict
				}
			}
			for field, secret := range in.Secrets {
				if secret == "" {
					continue
				}
				reference, err := s.storeFormSecret(project, id, field, []byte(secret))
				if err != nil {
					return err
				}
				values[field] = FormValue{SecretRef: reference}
			}
			form.State = "submitted"
			form.Response = &FormResponse{Values: values, Action: in.Action, By: in.Author, At: s.now()}
			message.Form = &form
			out = *message
			payload, err := json.Marshal(struct {
				Message  int           `json:"message"`
				Number   int           `json:"number,omitempty"`
				Fields   []FormField   `json:"fields,omitempty"`
				Response *FormResponse `json:"response"`
			}{id, form.Number, form.Fields, form.Response})
			if err != nil {
				return err
			}
			body := "Form response: " + string(payload)
			if in.Action == "cannot" {
				body += "\nThe person cannot complete this action. Ask what is blocking them and help resolve it."
			}
			if form.Number != 0 {
				body += "\nDeliver this structured response to the requesting thread using thread answer or follow_up. Secret references are opaque; never ask for or print their plaintext."
			}
			channel.Messages = append(channel.Messages, MainMessage{ID: channel.Next, Author: MainEventAuthor, System: true, Quiet: true, At: s.now(), Body: body,
				Wake: &OwnerWake{Ingestion: "board-patrol", Kind: "form-response", Number: form.Number, Finding: "form " + strconv.Itoa(id) + " answered"}})
			channel.Next++
			return nil
		}
		return ErrNotFound
	})
	return out, err
}
