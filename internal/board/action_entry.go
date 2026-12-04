package board

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
)

type ActionEntry struct {
	ComputerMessage int    `json:"computer_message,omitempty"`
	URL             string `json:"url,omitempty"`
}

var loginAction = regexp.MustCompile(`(?i)\b(sign(?:ing)?[ -]?in|log(?:ging)?[ -]?in|qr|oauth|authoriz(?:e|ation)|authenticate)\b|登录|登陆|扫码|掃碼|授权|授權`)
var earlierAction = regexp.MustCompile(`(?i)#[0-9]+|\b(?:earlier|previous) message\b|\bmessage above\b|上面那条|上面那條|上一条|上一條|之前那条|之前那條`)
var actionURL = regexp.MustCompile(`https?://[^\s<>"\x60]+`)

func usableActionURL(raw string) bool {
	parsed, err := url.Parse(raw)
	return err == nil && (parsed.Scheme == "https" || parsed.Scheme == "http") && parsed.Hostname() != "" && parsed.User == nil
}

func prepareActionEntry(body string, entry *ActionEntry) (string, error) {
	if entry != nil {
		if entry.ComputerMessage < 0 || entry.ComputerMessage > 0 && entry.URL != "" {
			return "", fmt.Errorf("%w: entry needs exactly one computer_message or URL", ErrInvalid)
		}
		if entry.URL != "" {
			if !usableActionURL(entry.URL) || strings.ContainsAny(entry.URL, "\r\n <>()") {
				return "", fmt.Errorf("%w: entry.url must be an absolute HTTP(S) authorization URL", ErrInvalid)
			}
			if !strings.Contains(body, entry.URL) {
				body += " " + entry.URL
			}
			return body, nil
		}
		if entry.ComputerMessage > 0 {
			return body, nil
		}
		return "", fmt.Errorf("%w: entry needs exactly one computer_message or URL", ErrInvalid)
	}
	if loginAction.MatchString(body) || earlierAction.MatchString(body) {
		for _, candidate := range actionURL.FindAllString(body, -1) {
			if usableActionURL(strings.TrimRight(candidate, ").,;!?")) {
				return body, nil
			}
		}
		return "", fmt.Errorf("%w: login requests need an actionable entry in this message: provide entry.computer_message from an active login screen or entry.url; references to earlier messages are not a login entry", ErrInvalid)
	}
	return body, nil
}

func attachActionComputer(channel *MainChannel, entry *ActionEntry, number int, now time.Time) (*MainMessage, error) {
	if entry == nil || entry.ComputerMessage == 0 {
		return nil, nil
	}
	for index := range channel.Messages {
		message := &channel.Messages[index]
		if message.ID != entry.ComputerMessage {
			continue
		}
		if !message.Agent || message.Computer == nil || message.Computer.State != "active" {
			break
		}
		if message.Form != nil && (message.Form.State != "pending" || message.Form.Number != number) || message.Proposal != nil && (message.Proposal.Decision == nil || message.Proposal.State != ProposalPending || message.Proposal.Decision.Number != number) {
			return nil, fmt.Errorf("%w: login screen already belongs to another or completed request", ErrConflict)
		}
		latest := true
		for _, later := range channel.Messages[index+1:] {
			if !later.System && !later.Quiet {
				latest = false
				break
			}
		}
		if latest {
			retireActiveComputers(channel, message.ID, now)
			if number > 0 && message.Computer.Number == 0 {
				message.Computer.Number = number
			}
			message.EditedAt = &now
			channel.Revision++
			return message, nil
		}
		computer := *message.Computer
		if number > 0 && computer.Number == 0 {
			computer.Number = number
		}
		message.Computer = &ComputerMessage{State: "done"}
		message.EditedAt = &now
		if message.Form != nil {
			message.Form.State = "closed"
		}
		if message.Proposal != nil {
			message.Proposal.State = ProposalClosed
		}
		retireActiveComputers(channel, 0, now)
		channel.Messages = append(channel.Messages, MainMessage{ID: channel.Next, Author: "owner", Agent: true, At: now, Computer: &computer})
		channel.Next++
		channel.Revision++
		return &channel.Messages[len(channel.Messages)-1], nil
	}
	return nil, fmt.Errorf("%w: entry.computer_message must name an active screen in this project; start a fresh login screen if it expired", ErrInvalid)
}

func retireOtherActionRequests(channel *MainChannel, target int, number int, now time.Time) {
	if number == 0 {
		return
	}
	for index := range channel.Messages {
		message := &channel.Messages[index]
		if message.ID == target {
			continue
		}
		retired := false
		if message.Form != nil && message.Form.Number == number && message.Form.State == "pending" {
			message.Form.State = "closed"
			retired = true
		}
		if message.Proposal != nil && message.Proposal.Decision != nil && message.Proposal.Decision.Number == number && message.Proposal.State == ProposalPending {
			message.Proposal.State = ProposalClosed
			retired = true
		}
		if retired {
			if message.Computer != nil {
				message.Computer.State = "done"
			}
			message.EditedAt = &now
			channel.Revision++
		}
	}
}

func actionEntryChanges(channel MainChannel, posted MainMessage, number int) []MainMessage {
	source := 0
	if posted.Form != nil && posted.Form.Entry != nil {
		source = posted.Form.Entry.ComputerMessage
	}
	if posted.Proposal != nil && posted.Proposal.Decision != nil && posted.Proposal.Decision.Entry != nil {
		source = posted.Proposal.Decision.Entry.ComputerMessage
	}
	var changed []MainMessage
	for _, message := range channel.Messages {
		if message.ID == source || message.ID == posted.ID || posted.Computer != nil && message.Computer != nil && message.Computer.ID == posted.Computer.ID || number > 0 && (message.Form != nil && message.Form.Number == number || message.Proposal != nil && message.Proposal.Decision != nil && message.Proposal.Decision.Number == number) {
			changed = append(changed, message)
		}
	}
	return changed
}
