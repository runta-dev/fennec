package board

import "strings"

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
		if message.Quiet && message.Wake != nil && (message.Wake.Kind == "align" ||
			(message.Wake.Kind == "agenda" && strings.Contains(message.Body, "## Weekly agenda card"))) {
			continue
		}
		if !agendaEvent(message) {
			if proposal := message.Proposal; proposal != nil && (proposal.Action == ProposeAgenda || proposal.Agenda != nil) {
				if strings.TrimSpace(message.Body) == "" && proposal.Agenda != nil {
					message.Body = strings.Join(append(append(append([]string{}, proposal.Agenda.Direction...), proposal.Agenda.Done...), proposal.Agenda.Plan...), "\n")
				}
				if title := strings.TrimSpace(proposal.Watcher.Title); title != "" {
					message.Body = "**" + title + "**\n\n" + message.Body
				}
				if strings.TrimSpace(message.Body) == "" {
					message.Body = "Roadmap"
				}
				message.Proposal = nil
			}
			visible = append(visible, message)
		}
	}
	return visible
}
