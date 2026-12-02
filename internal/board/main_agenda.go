package board

func agendaEvent(message MainMessage) bool {
	return message.System && (message.Author == "agenda" ||
		(message.Author == MainEventAuthor && message.Body == "Agenda updated" &&
			message.Event != nil && message.Event.Number == 0 && message.Event.Ref == "" &&
			message.Event.Status == "" && message.Event.Title == "" &&
			(message.Event.State == "" || message.Event.State == "agenda_updated")))
}

func withoutAgendaEvents(messages []MainMessage) []MainMessage {
	visible := make([]MainMessage, 0, len(messages))
	for _, message := range messages {
		if !agendaEvent(message) {
			visible = append(visible, message)
		}
	}
	return visible
}
