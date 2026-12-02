package board

import "strings"

const MainRetryText = "Temporarily unable to reply. Your message is saved and will be retried automatically."
const MainFailedText = "Unable to complete the reply. Please try again."

func visibleMainMessage(message MainMessage) (MainMessage, bool) {
	if !message.Agent || message.Author != "owner" || message.System || message.Model != "" ||
		message.Notice != "" || len(message.Attachments) != 0 || len(message.Reviews) != 0 ||
		len(message.ReplyTo) != 0 || len(message.ReviewItems) != 0 || len(message.Watchers) != 0 ||
		message.Quote != nil || message.Proposal != nil {
		return message, true
	}
	if message.Body == "The owner agent could not answer: context canceled" {
		return message, false
	}
	if strings.HasPrefix(message.Body, "The owner agent could not answer: ") || message.Body == "The owner agent stopped without replying." {
		message.Body, message.Notice = MainFailedText, "reply_failed"
	} else if strings.HasPrefix(message.Body, "The owner agent can't reach Magpie (") &&
		strings.Contains(message.Body, "), the only model gateway it is allowed to use: ") &&
		strings.Contains(message.Body, ". Your message is kept: it will be answered as soon as Magpie is back (next try in ") && strings.HasSuffix(message.Body, ").") {
		message.Body, message.Notice = MainRetryText, "reply_retrying"
	}
	return message, true
}
