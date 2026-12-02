package board

import "strings"

func validateQuestionForm(form MessageForm, question *Question) error {
	if !question.Answerable() || form.QuestionID != question.ID {
		return ErrConflict
	}
	if question.Kind == "permission" {
		if form.Kind != "decision" {
			return ErrInvalid
		}
		return nil
	}
	if form.Kind == "form" && len(question.Items) == 0 && len(form.Fields) == 1 && form.Fields[0].Kind == "text" && form.Fields[0].Required {
		return nil
	}
	if form.Kind != "form" || len(form.Fields) != len(question.Items) {
		return ErrInvalid
	}
	for index, item := range question.Items {
		field := form.Fields[index]
		if field.Label != item.Question || !field.Required {
			return ErrInvalid
		}
		if len(item.Options) == 0 {
			if field.Kind != "text" {
				return ErrInvalid
			}
			continue
		}
		kind := "single"
		if item.MultiSelect {
			kind = "multi"
		}
		if field.Kind != kind || len(field.Options) != len(item.Options) {
			return ErrInvalid
		}
		for optionIndex, option := range item.Options {
			if field.Options[optionIndex].Label != option.Label {
				return ErrInvalid
			}
		}
	}
	return nil
}

func (s Store) answerFormQuestion(project string, message MainMessage) error {
	form := message.Form
	answer := Answer{Question: form.QuestionID, Author: form.Response.By}
	if form.Kind == "decision" {
		allow := form.Response.Action == "approve"
		answer.Allow = &allow
	} else {
		var typed []string
		for _, field := range form.Fields {
			value := form.Response.Values[field.ID]
			var picks []int
			var labels []string
			text := ""
			for _, selected := range value.Picks {
				for index, option := range field.Options {
					if option.ID == selected {
						picks = append(picks, index)
						labels = append(labels, option.Label)
					}
				}
			}
			if value.Other != "" {
				picks = nil
				text = strings.Join(append(labels, value.Other), " + ")
			} else if value.Text != "" {
				text = value.Text
			}
			answer.Texts = append(answer.Texts, text)
			if text != "" {
				typed = append(typed, text)
			}
			answer.Picks = append(answer.Picks, picks)
		}
		answer.Text = strings.Join(typed, "\n")
		request, err := s.Request(project, form.Number)
		if err != nil {
			return err
		}
		if request.Question != nil && len(request.Question.Items) == 0 {
			answer.Texts = nil
			answer.Picks = nil
		}
	}
	_, err := s.answer(project, form.Number, answer, message.ID, form.Session)
	return err
}
