package board

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const agendaVersionKey = "_agenda"

func legacyAgendaEvent(message MainMessage) bool {
	return message.System && message.Author == MainEventAuthor && message.Body == "Agenda updated" &&
		message.Event != nil && message.Event.Number == 0 && message.Event.Ref == "" &&
		message.Event.Status == "" && message.Event.Title == "" &&
		(message.Event.State == "" || message.Event.State == "agenda_updated")
}

func (s Store) agendaSnapshot(project string) (string, string, error) {
	data, err := os.ReadFile(filepath.Join(s.knowledgeDir(project), "AGENDA.md"))
	if err != nil {
		return "", "", err
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	if _, body, ok := splitFrontMatter(text); ok {
		text = body
	}
	text = strings.TrimSpace(text)
	return text, fmt.Sprintf("%x", sha256.Sum256([]byte(text))), nil
}

func (s Store) noteMainAgenda(project string) error {
	if err := checkMainProject(project); err != nil {
		return err
	}
	_, version, err := s.agendaSnapshot(project)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	channel, err := s.Main(project)
	if err != nil {
		return err
	}
	needsRepair := false
	for _, message := range channel.Messages {
		needsRepair = needsRepair || legacyAgendaEvent(message)
	}
	_, snapshotErr := os.Stat(s.agendaSnapshotPath(project, version))
	if channel.Ends[agendaVersionKey] == version && !needsRepair && snapshotErr == nil {
		return nil
	}
	_, err = s.changeMain(project, func(channel *MainChannel) error {
		var repaired []MainMessage
		for index, message := range channel.Messages {
			if legacyAgendaEvent(message) {
				message.Author, message.Event = "agenda", nil
				channel.Messages[index] = message
				repaired = append(repaired, message)
			}
		}
		if err := s.upsertArchive(project, repaired); err != nil {
			return err
		}
		body, version, err := s.agendaSnapshot(project)
		if err != nil {
			return err
		}
		if err := s.saveAgendaSnapshot(project, version, body); err != nil {
			return err
		}
		if channel.Ends[agendaVersionKey] == version {
			return nil
		}
		first := channel.Ends[agendaVersionKey] == ""
		previous := channel.Ends[agendaVersionKey]
		if channel.Ends == nil {
			channel.Ends = map[string]string{}
		}
		channel.Ends[agendaVersionKey] = version
		if first {
			return nil
		}
		if err := writeJSON(s.agendaUpdatePath(project, channel.Next), agendaUpdateVersions{Before: previous, After: version}); err != nil {
			return err
		}
		channel.Messages = append(channel.Messages, MainMessage{
			ID: channel.Next, Author: "agenda", Agent: true, System: true,
			At: s.now(), Body: "Agenda updated",
		})
		channel.Next++
		return nil
	})
	return err
}
