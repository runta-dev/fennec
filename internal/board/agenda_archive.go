package board

import (
	"strings"
)

type AgendaSection struct {
	Title      string `json:"title"`
	Role       string `json:"role"`
	Body       string `json:"body"`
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
		// FEN-926: Shipped / Done sections are retired and omitted from Roadmap.
		if role == AgendaDone {
			continue
		}
		section := AgendaSection{Title: title, Role: role, Body: strings.TrimSpace(body[start:end]), start: start, end: end}
		sections = append(sections, section)
	}
	return sections
}
