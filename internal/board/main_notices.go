package board

import "strings"

const MainRetryText = "Temporarily unable to reply. Your message is saved and will be retried automatically."
const MainFailedText = "Unable to complete the reply. Please try again."

// MainSignInNotice marks the owner's notice that no agent account or API key
// can answer on the cloud computer (FEN-902). Clients show it in the
// person's language; MainSignInText is the fallback body.
const MainSignInNotice = "agent_sign_in"
const MainSignInText = "Sign in to an agent in the menu bar to get replies."

// isHiddenMainMessage reports whether message is hidden from channel views:
// either explicitly marked Hidden (FEN-1139) or a legacy collapsed review-list
// stub ("Moved below" or its Chinese equivalent) from FEN-1139's initial rollout.
// Allow-listed in cmd/check-english.
func isHiddenMainMessage(message MainMessage) bool {
	if message.Hidden {
		return true
	}
	return message.Agent && message.Author == "owner" && !message.System && !message.Quiet &&
		message.EditedAt != nil && message.Notice == "" &&
		len(message.Reviews) == 0 && len(message.ReviewItems) == 0 &&
		len(message.Attachments) == 0 && len(message.Previews) == 0 &&
		message.Quote == nil && message.Proposal == nil && message.Form == nil && message.Computer == nil &&
		(message.Body == "Moved below" || message.Body == "已移到下方")
}

func visibleMainMessage(message MainMessage) (MainMessage, bool) {
	if isHiddenMainMessage(message) {
		return message, false
	}
	if message.Agent && message.Author == "owner" && (message.Notice == "reply_failed" || message.Notice == "reply_retrying") {
		return message, false
	}
	if !message.Agent || message.Author != "owner" || message.System || message.Model != "" ||
		message.Notice != "" || len(message.Attachments) != 0 || len(message.Reviews) != 0 ||
		len(message.ReplyTo) != 0 || len(message.ReviewItems) != 0 || len(message.Watchers) != 0 ||
		message.Quote != nil || message.Proposal != nil {
		return message, true
	}
	if message.Body == MainFailedText || message.Body == MainRetryText {
		return message, false
	}
	if strings.HasPrefix(message.Body, "The owner agent could not answer: ") || message.Body == "The owner agent stopped without replying." {
		return message, false
	} else if strings.HasPrefix(message.Body, "The owner agent can't reach Magpie (") &&
		strings.Contains(message.Body, "), the only model gateway it is allowed to use: ") &&
		strings.Contains(message.Body, ". Your message is kept: it will be answered as soon as Magpie is back (next try in ") && strings.HasSuffix(message.Body, ").") {
		return message, false
	}
	return message, true
}
