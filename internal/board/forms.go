package board

import (
	"encoding/json"
	"errors"
	"fennec/internal/formvault"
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
	ID       string            `json:"id"`
	Label    string            `json:"label"`
	Kind     string            `json:"kind"`
	Required bool              `json:"required,omitempty"`
	Options  []FormOption      `json:"options,omitempty"`
	Other    bool              `json:"other,omitempty"`
	Format   string            `json:"format,omitempty"`
	Use      *formvault.Target `json:"use,omitempty"`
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
	Previews   []PreviewReference `json:"previews,omitempty"`
	Entry      *ActionEntry       `json:"entry,omitempty"`
	Kind       string             `json:"kind"`
	Fields     []FormField        `json:"fields,omitempty"`
	Stepwise   bool               `json:"stepwise,omitempty"`
	Number     int                `json:"number,omitempty"`
	Session    string             `json:"session,omitempty"`
	QuestionID string             `json:"question_id,omitempty"`
	State      string             `json:"state"`
	Response   *FormResponse      `json:"response,omitempty"`
	Delivered  bool               `json:"delivered,omitempty"`
	// Outbound names the draft a decision approves sending (FEN-715): an
	// email reply, a Linear or Notion comment. Its message shows the exact
	// text, so it may be longer than a question.
	Outbound string `json:"outbound,omitempty"`
}

// OutboundPreviewMax caps the message of an outbound decision: the full
// draft, which the person must see before it is sent.
const OutboundPreviewMax = 16000

type FormSubmission struct {
	Values  map[string]FormValue `json:"values"`
	Secrets map[string]string    `json:"secrets,omitempty"`
	Action  string               `json:"action,omitempty"`
	Author  string               `json:"author"`
	Reason  string               `json:"reason,omitempty"`
}

var (
	formID     = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_-]{0,63}$`)
	formNumber = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)
)

func (form MessageForm) validate() error {
	if form.Kind != "form" && form.Kind != "decision" && form.Kind != "task" {
		return fmt.Errorf("%w: form kind", ErrInvalid)
	}
	if form.Outbound != "" && (form.Kind != "decision" || form.Number != 0 || !formID.MatchString(form.Outbound)) {
		return ErrInvalid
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
		if field.Use != nil && (field.Kind != "password" || field.Use.Validate() != nil) {
			return ErrInvalid
		}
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
	question, legacy := extractLegacyPreviews(question)
	form.Previews = append(form.Previews, legacy...)
	if _, err := previewAttachments(form.Previews); err != nil {
		return MainMessage{}, err
	}
	form.Previews = s.enrichPreviews(form.Previews)
	if form.Kind == "task" || form.Entry != nil {
		var err error
		question, err = prepareActionEntry(question, form.Entry)
		if err != nil {
			return MainMessage{}, err
		}
	}
	if _, err := s.Project(project); err != nil {
		return MainMessage{}, err
	}
	limit := 2000
	if form.Outbound != "" {
		limit = OutboundPreviewMax
	}
	if !validText(strings.TrimSpace(question), limit) {
		return MainMessage{}, ErrInvalid
	}
	if err := form.validate(); err != nil {
		return MainMessage{}, err
	}
	definition, _ := json.Marshal(form.Fields)
	if len(definition) > 6000 {
		return MainMessage{}, ErrInvalid
	}
	for _, field := range form.Fields {
		if field.Kind == "password" && s.FormSecrets == nil {
			return MainMessage{}, fmt.Errorf("%w: secure input is unavailable", ErrInvalid)
		}
		if _, bound := s.FormSecrets.(BoundFormSecretStore); bound && field.Kind == "password" && field.Use == nil {
			return MainMessage{}, fmt.Errorf("%w: password field needs its one-time use destination", ErrInvalid)
		}
	}
	if form.Number != 0 {
		request, err := s.Request(project, form.Number)
		if err != nil {
			return MainMessage{}, err
		}
		if request.Status == Resolved || form.Session != "" && form.Session != request.Session {
			return MainMessage{}, ErrConflict
		}
		form.Session = request.Session
		if request.Asking() && request.Question.Answerable() {
			if form.QuestionID != "" && form.QuestionID != request.Question.ID {
				return MainMessage{}, ErrConflict
			}
			form.QuestionID = request.Question.ID
			if err := validateQuestionForm(form, request.Question); err != nil {
				return MainMessage{}, err
			}
		} else if form.QuestionID != "" {
			return MainMessage{}, ErrConflict
		}
	} else if form.QuestionID != "" {
		return MainMessage{}, ErrInvalid
	}
	form.State, form.Response, form.Delivered = "pending", nil, false
	var out MainMessage
	edited := false
	changed, err := s.changeMain(project, func(channel *MainChannel) error {
		now := s.now()
		target, err := attachActionComputer(channel, form.Entry, form.Number, now)
		if err != nil {
			return err
		}
		if target != nil {
			retireOtherActionRequests(channel, target.ID, form.Number, now)
			formCopy := form
			target.Body, target.Notify = strings.TrimSpace(question), true
			target.Proposal = nil
			target.Form = &formCopy
			out, edited = *target, true
		}
		// FEN-688: when a thread already has a pending unanswered form, edit it
		// in place silently instead of posting a duplicate form message.
		if form.Number > 0 && target == nil {
			for i := len(channel.Messages) - 1; i >= 0; i-- {
				f := channel.Messages[i].Form
				if f != nil && f.Number == form.Number && f.State == "pending" {
					existing := &channel.Messages[i]
					if form.Entry != nil && (form.Entry.URL != "" && existing.Computer != nil || existing.Body != strings.TrimSpace(question) && i < len(channel.Messages)-1) {
						break
					}
					formCopy := form
					existing.Body = strings.TrimSpace(question)
					existing.Form = &formCopy
					existing.EditedAt = &now
					channel.Revision++
					out = *existing
					edited = true
					break
				}
			}
		}
		if !edited {
			retireOtherActionRequests(channel, 0, form.Number, now)
			formCopy := form
			out = MainMessage{ID: channel.Next, Author: "owner", Agent: true, Notify: true, Body: strings.TrimSpace(question), At: now, Form: &formCopy}
			channel.Next++
			channel.Messages = append(channel.Messages, out)
		}
		return nil
	})
	if err == nil && (edited || form.Entry != nil) {
		logArchive(project, s.upsertArchive(project, actionEntryChanges(changed, out, form.Number)))
	}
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
			if value.Text != "" || len(value.Picks) != 0 || value.Other != "" || len(in.Secrets[field.ID]) > 65536 || field.Required && in.Secrets[field.ID] == "" {
				return bad()
			}
			if sealed := in.Secrets[field.ID]; sealed != "" {
				if _, err := formvault.SealedReference(sealed); err != nil {
					return bad()
				}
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
					if !formNumber.MatchString(value.Text) {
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
	channel, err := s.Main(project)
	if err != nil {
		return MainMessage{}, err
	}
	for _, message := range channel.Messages {
		if message.ID == id && message.Form == nil && message.Proposal != nil {
			return s.submitProposalAction(project, id, in)
		}
	}
	var out MainMessage
	onboardPending := false
	if book, bookErr := s.WatcherBook(project); bookErr == nil && book.Agenda != nil &&
		!book.Agenda.Onboarded.IsZero() && book.Agenda.OnboardAnswered.IsZero() {
		onboardPending = true
	}
	onboardAnswered := false
	_, err = s.changeMain(project, func(channel *MainChannel) error {
		for index := range channel.Messages {
			message := &channel.Messages[index]
			if message.ID != id || message.Form == nil {
				continue
			}
			form := *message.Form
			if form.State == "closed" {
				return ErrConflict
			}
			if form.State != "pending" {
				return ErrDecided
			}
			values, err := validateFormSubmission(form, in)
			if err != nil {
				return err
			}
			encoded, _ := json.Marshal(values)
			if len(encoded) > 6000 {
				return ErrInvalid
			}
			if form.Number != 0 {
				request, err := s.Request(project, form.Number)
				if err != nil {
					return err
				}
				if request.Status == Resolved || request.Session != form.Session {
					return ErrConflict
				}
				if form.QuestionID != "" && (!request.Asking() || request.Question == nil || request.Question.ID != form.QuestionID || request.Answer != nil) {
					return ErrConflict
				}
			}
			for field, secret := range in.Secrets {
				if secret == "" {
					continue
				}
				reference, err := s.storeFormSecret(project, id, form, field, []byte(secret))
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
				body += "\nThe person cannot complete this action. First check whether the requested step is necessary, already satisfied, or can be completed using existing authorized setup. A cannot response does not establish a failed attempt. Resolve what you can; ask only for the remaining missing information or human action."
			}
			if form.Outbound != "" {
				if in.Action == "approve" {
					body += "\nThe person approved outbound draft " + form.Outbound + " exactly as shown. Send it now with outbound action=send draft=" + form.Outbound + "; do not change it. To change anything, make a new draft for them to approve."
				} else {
					body += "\nThe person turned down outbound draft " + form.Outbound + ". It was not sent and cannot be. If their messages say what to change, make a new draft; otherwise ask them in one short line."
				}
			}
			if form.Number != 0 {
				body += "\nThe board delivers this structured response to the requesting thread. Do not send it a second time. Secret references are opaque; never ask for or print their plaintext."
			} else if onboardPending && form.Kind == "form" {
				onboardAnswered = true
				body += "\nThis answers the project onboarding form. Use the person's selections to propose initial plain-text Goals for human confirmation and concrete Working/Next items in AGENDA.md (via knowledge, using the three-section Goals / Working / Next format — no OKRs or [O·KR] tags), briefly confirm what you will take on first, and offer a concrete next step in their language. Discuss proposed goals in ordinary conversation."
			}
			channel.Messages = append(channel.Messages, MainMessage{ID: channel.Next, Author: MainEventAuthor, System: true, Quiet: true, At: s.now(), Body: body,
				Wake: &OwnerWake{Ingestion: "board-patrol", Kind: "form-response", Number: form.Number, Finding: "form " + strconv.Itoa(id) + " answered"}})
			channel.Next++
			return nil
		}
		return ErrNotFound
	})
	if err == nil && onboardAnswered {
		_, _ = s.ChangeAgenda(project, func(a *AgendaBook) error {
			if a.OnboardAnswered.IsZero() {
				a.OnboardAnswered = s.now()
			}
			return nil
		})
	}
	if err == nil && out.Form != nil && out.Form.Number != 0 {
		_ = s.deliverFormResponse(project, out)
	}
	return out, err
}

func (s Store) deliverFormResponse(project string, message MainMessage) error {
	form := message.Form
	if form == nil || form.Response == nil || form.Number == 0 || form.Delivered {
		return nil
	}
	var deliveryErr error
	if form.QuestionID != "" {
		deliveryErr = s.answerFormQuestion(project, message)
	} else {
		deliveryErr = s.appendFormResponse(project, message)
	}
	if deliveryErr != nil {
		return deliveryErr
	}
	_, err := s.changeMain(project, func(channel *MainChannel) error {
		for index := range channel.Messages {
			if channel.Messages[index].ID == message.ID && channel.Messages[index].Form != nil {
				channel.Messages[index].Form.Delivered = true
				return nil
			}
		}
		return ErrNotFound
	})
	return err
}

func (s Store) appendFormResponse(project string, message MainMessage) error {
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	form := message.Form
	request, err := s.Request(project, form.Number)
	if err != nil {
		return err
	}
	uid := fmt.Sprintf("form-%s-%d", project, message.ID)
	for _, existing := range request.Messages {
		if existing.UID == uid {
			return nil
		}
	}
	if request.Session != form.Session || request.Status == Resolved {
		return ErrConflict
	}
	payload, err := json.Marshal(struct {
		*FormResponse
		Fields []FormField `json:"fields,omitempty"`
	}{form.Response, form.Fields})
	if err != nil {
		return err
	}
	request.Messages = append(request.Messages, Message{UID: uid, ID: len(request.Messages) + 1, Author: form.Response.By,
		Body: "Form response: " + string(payload), FollowUp: true, At: s.now()})
	request.Updated = s.now()
	if request.Status == Working || request.Status == Unknown {
		return s.commit(s.requestPath(project, form.Number), request)
	}
	proj, err := s.Project(project)
	if err != nil {
		return err
	}
	_, err = s.commitBegun(proj, request)
	return err
}

func (s Store) closeStaleForms(project string, channel MainChannel) (bool, error) {
	changed := false
	for _, message := range channel.Messages {
		if message.Form != nil && message.Form.State == "pending" && message.Form.Number != 0 {
			form := message.Form
			request, requestErr := s.sharedRequest(project, form.Number)
			stale := requestErr == nil && (request.Status == Resolved || request.Status == Review || request.Status == Failed || request.Session != form.Session || form.QuestionID != "" && (!request.Asking() || request.Question == nil || request.Question.ID != form.QuestionID || request.Answer != nil))
			if stale || errors.Is(requestErr, ErrNotFound) {
				_, err := s.changeMain(project, func(channel *MainChannel) error {
					for index := range channel.Messages {
						current := &channel.Messages[index]
						if current.ID == message.ID && current.Form != nil && current.Form.State == "pending" {
							current.Form.State = "closed"
							channel.Next++
						}
					}
					return nil
				})
				if err != nil {
					return changed, err
				}
				changed = true
				continue
			}
		}
		if message.Proposal != nil && message.Proposal.Decision != nil && message.Proposal.State == ProposalPending && message.Proposal.Decision.Number != 0 {
			request, requestErr := s.sharedRequest(project, message.Proposal.Decision.Number)
			closeProposal := errors.Is(requestErr, ErrNotFound) || requestErr == nil && (request.Status == Resolved || request.Status == Review || request.Status == Failed)
			finishComputer := !closeProposal && requestErr == nil && request.Status != NeedsYou && message.Computer != nil && message.Computer.State == "active"
			if closeProposal || finishComputer {
				_, err := s.changeMain(project, func(channel *MainChannel) error {
					for index := range channel.Messages {
						current := &channel.Messages[index]
						if current.ID != message.ID {
							continue
						}
						if closeProposal && current.Proposal != nil && current.Proposal.State == ProposalPending {
							current.Proposal.State = ProposalClosed
							channel.Next++
						} else if finishComputer && current.Computer != nil && current.Computer.State == "active" {
							current.Computer.State = "done"
							channel.Next++
						}
					}
					return nil
				})
				if err != nil {
					return changed, err
				}
				changed = true
				continue
			}
		}
		if message.Computer != nil && message.Computer.State == "active" && message.Computer.Number != 0 {
			request, requestErr := s.sharedRequest(project, message.Computer.Number)
			stale := errors.Is(requestErr, ErrNotFound) || requestErr == nil && (request.Status == Resolved || request.Status == Review || request.Status == Failed)
			if stale {
				_, err := s.changeMain(project, func(channel *MainChannel) error {
					for index := range channel.Messages {
						current := &channel.Messages[index]
						if current.ID == message.ID && current.Computer != nil && current.Computer.State == "active" {
							current.Computer.State = "done"
							channel.Next++
						}
					}
					return nil
				})
				if err != nil {
					return changed, err
				}
				changed = true
			}
		}
	}
	return changed, nil
}

func (s Store) retryFormResponses(project string) error {
	entry, err := s.cachedMainEntry(project)
	if err != nil {
		return err
	}
	if !entry.hasUndeliveredForm {
		return nil
	}
	channel, err := s.Main(project)
	if err != nil {
		return err
	}
	for _, message := range channel.Messages {
		if message.Form == nil || message.Form.State != "submitted" || message.Form.Delivered || message.Form.Number == 0 {
			continue
		}
		if err := s.deliverFormResponse(project, message); err != nil {
			if errors.Is(err, ErrConflict) || errors.Is(err, ErrNotFound) {
				_, closeErr := s.changeMain(project, func(channel *MainChannel) error {
					for index := range channel.Messages {
						if channel.Messages[index].ID == message.ID && channel.Messages[index].Form != nil {
							channel.Messages[index].Form.State = "closed"
							channel.Messages[index].Form.Delivered = true
						}
					}
					return nil
				})
				if closeErr != nil {
					return closeErr
				}
				continue
			}
			return err
		}
	}
	return nil
}
