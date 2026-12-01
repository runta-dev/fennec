package board

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func (s Store) agendaVersion(project string) (string, error) {
	data, err := os.ReadFile(filepath.Join(s.knowledgeDir(project), "AGENDA.md"))
	if err != nil {
		return "", err
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	if _, body, ok := splitFrontMatter(text); ok {
		text = body
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.TrimSpace(text)))), nil
}

func (s Store) noteMainAgenda(project string) error {
	if err := checkMainProject(project); err != nil {
		return err
	}
	version, err := s.agendaVersion(project)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	channel, err := s.Main(project)
	if err != nil || channel.AgendaVersion == version {
		return err
	}
	_, err = s.changeMain(project, func(channel *MainChannel) error {
		version, err := s.agendaVersion(project)
		if err != nil {
			return err
		}
		if channel.AgendaVersion == version {
			return nil
		}
		first := channel.AgendaVersion == ""
		channel.AgendaVersion = version
		if first {
			return nil
		}
		channel.Messages = append(channel.Messages, MainMessage{
			ID: channel.Next, Author: MainEventAuthor, Agent: true, System: true,
			At: s.now(), Body: "Agenda updated",
			Event: &MainEvent{Kind: "agenda_updated"},
		})
		channel.Next++
		return nil
	})
	return err
}
