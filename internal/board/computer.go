package board

import (
	"errors"
	"regexp"
	"strings"
)

type ComputerMessage struct {
	ID    string `json:"id"`
	State string `json:"state"`
}

func (s Store) PostComputer(project, body, id string) (MainMessage, error) {
	if !regexp.MustCompile(`^[a-f0-9]{32}$`).MatchString(id) || strings.TrimSpace(body) == "" {
		return MainMessage{}, errors.New("invalid computer message")
	}
	var message MainMessage
	_, err := s.changeMain(project, func(channel *MainChannel) error {
		message = MainMessage{ID: channel.Next, Author: "owner", Agent: true, Body: body, At: s.now(), Computer: &ComputerMessage{ID: id, State: "active"}}
		channel.Next++
		channel.Messages = append(channel.Messages, message)
		return nil
	})
	return message, err
}

func (s Store) FinishComputer(project, id, state string) error {
	if state != "done" && state != "failed" {
		return errors.New("invalid computer state")
	}
	_, err := s.changeMain(project, func(channel *MainChannel) error {
		for index := range channel.Messages {
			message := &channel.Messages[index]
			if message.Computer != nil && message.Computer.ID == id {
				message.Computer.State = state
				return nil
			}
		}
		return errors.New("computer message not found")
	})
	return err
}
