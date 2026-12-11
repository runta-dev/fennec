package board

import (
	"errors"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type ComputerMessage struct {
	ID     string `json:"id"`
	State  string `json:"state"`
	Number int    `json:"number,omitempty"`
}

type storedComputer struct {
	At       time.Time       `json:"at"`
	Computer ComputerMessage `json:"computer"`
}

func (s Store) readComputers(project string, channel *MainChannel) error {
	var saved map[int]storedComputer
	err := readJSON(filepath.Join(s.MainDir(project), "computers.json"), &saved)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	for index := range channel.Messages {
		message := &channel.Messages[index]
		if record, ok := saved[message.ID]; ok && message.Agent && record.At.Equal(message.At) {
			computer := record.Computer
			message.Computer = &computer
		}
	}
	return nil
}

func (s Store) writeComputers(project string, channel MainChannel) error {
	saved := make(map[int]storedComputer)
	for _, message := range channel.Messages {
		if message.Computer != nil {
			saved[message.ID] = storedComputer{At: message.At, Computer: *message.Computer}
		}
	}
	if len(saved) == 0 {
		return nil
	}
	return writeJSON(filepath.Join(s.MainDir(project), "computers.json"), saved)
}

func (s Store) ComputerState(project, id string) (string, error) {
	if err := checkMainProject(project); err != nil {
		return "", err
	}
	var saved map[int]storedComputer
	if err := readJSON(filepath.Join(s.MainDir(project), "computers.json"), &saved); err != nil {
		return "", err
	}
	for _, record := range saved {
		if record.Computer.ID == id {
			return record.Computer.State, nil
		}
	}
	return "", ErrNotFound
}

func finishAnsweredComputers(channel *MainChannel) {
	for index := range channel.Messages {
		message := &channel.Messages[index]
		if message.Computer == nil || message.Computer.State != "active" {
			continue
		}
		if message.Form != nil && message.Form.State != "pending" || message.Proposal != nil && message.Proposal.State != ProposalPending {
			message.Computer.State = "done"
			channel.Revision++
		}
	}
}

// retireActiveComputers marks every earlier active computer screen in the
// channel (other than keepMessageID) as done so at most one live screen for
// this cloud computer stays active in the channel (FEN-921).
func retireActiveComputers(channel *MainChannel, keepMessageID int, now time.Time) {
	for index := range channel.Messages {
		message := &channel.Messages[index]
		if message.ID == keepMessageID || message.Computer == nil || message.Computer.State != "active" {
			continue
		}
		message.Computer.State = "done"
		message.EditedAt = &now
		channel.Revision++
	}
}

func (s Store) PostComputer(project, body, id string) (MainMessage, error) {
	return s.PostComputerForThread(project, body, id, 0)
}

var computerIDPattern = regexp.MustCompile(`^[a-f0-9]{32}$`)

func (s Store) PostComputerForThread(project, body, id string, number int) (MainMessage, error) {
	return s.PostComputerForThreadKeeping(project, body, id, number, 0)
}

// PostComputerForThreadKeeping posts a new active computer screen and retires
// earlier active screens in the channel except keepMessageID (FEN-1198: keeps
// a screen the user is actively interacting with alive).
func (s Store) PostComputerForThreadKeeping(project, body, id string, number, keepMessageID int) (MainMessage, error) {
	if !computerIDPattern.MatchString(id) || strings.TrimSpace(body) == "" || number < 0 {
		return MainMessage{}, errors.New("invalid computer message")
	}
	var message MainMessage
	_, err := s.changeMain(project, func(channel *MainChannel) error {
		now := s.now()
		retireActiveComputers(channel, keepMessageID, now)
		message = MainMessage{ID: channel.Next, Author: "owner", Agent: true, Body: body, At: now, Computer: &ComputerMessage{ID: id, State: "active", Number: number}}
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
		found := false
		for index := range channel.Messages {
			message := &channel.Messages[index]
			if message.Computer != nil && message.Computer.ID == id {
				found = true
				if message.Computer.State == state {
					continue
				}
				message.Computer.State = state
				channel.Next++
			}
		}
		if found {
			return nil
		}
		return errors.New("computer message not found")
	})
	return err
}
