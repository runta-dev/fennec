package board

import (
	"strings"
	"time"
)

type AgendaSection struct {
	Title      string            `json:"title"`
	Role       string            `json:"role"`
	Body       string            `json:"body"`
	Objectives []AgendaObjective `json:"objectives,omitempty"`
	Remainder  string            `json:"remainder,omitempty"`
	start, end int
}

func agendaSections(body string) []AgendaSection {
	var sections []AgendaSection
	matches := headingRE.FindAllStringSubmatchIndex(body, -1)
	for index, match := range matches {
		if match[3]-match[2] != 2 || inFence(body, match[0]) {
			continue
		}
		title := strings.TrimSpace(body[match[4]:match[5]])
		start, end := match[1], len(body)
		if start < len(body) && body[start] == '\n' {
			start++
		}
		for _, next := range matches[index+1:] {
			if next[3]-next[2] <= 2 && !inFence(body, next[0]) {
				end = next[0]
				break
			}
		}
		role, _ := AgendaRole(title)
		section := AgendaSection{Title: title, Role: role, Body: strings.TrimSpace(body[start:end]), start: start, end: end}
		if role == AgendaNow {
			section.Objectives, section.Remainder = AgendaObjectives(section.Body)
		}
		sections = append(sections, section)
	}
	return sections
}

func (s Store) alignArchivedAgenda(project string, at time.Time) error {
	_, err := s.ChangeAgenda(project, func(book *AgendaBook) error {
		book.Aligned = at
		return nil
	})
	return err
}

func (s Store) ArchiveAgenda(project string) (Concept, error) {
	if _, _, err := s.EditKnowledge(project, KnowledgeEdit{ID: AgendaDoc, Action: KnowledgeArchiveDone}); err != nil {
		return Concept{}, err
	}
	return s.Agenda(project)
}

func (s Store) ReorderAgendaObjectives(project string, order []string) (Concept, error) {
	if _, _, err := s.EditKnowledge(project, KnowledgeEdit{ID: AgendaDoc, Action: KnowledgeReorderObjectives, Order: order}); err != nil {
		return Concept{}, err
	}
	return s.Agenda(project)
}
