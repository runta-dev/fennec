package board

// Thread notices about a Mac the agent is waiting for (FEN-830), in the
// person's language. Allow-listed in cmd/check-english.

import "fmt"

func macWaitNotice(r Request, name string) string {
	if threadInChinese(r) {
		return "在等 " + name + "：这台 Mac 合盖或离线了，要用它的步骤先停在这里。开盖或恢复联网后会自动继续。"
	}
	return "Waiting for " + name + ": this Mac is asleep or offline, so the step that needs it is paused. It continues automatically once the Mac is awake and online."
}

func macBackNotice(r Request, name string) string {
	if threadInChinese(r) {
		return name + " 已重新连上，继续。"
	}
	return name + " is back online; continuing."
}

// macWaitNotification is the phone notification for a wait that started:
// which Mac, which request, and that it resumes by itself.
func macWaitNotification(s Store, r Request, project, name string) Notification {
	ref := fmt.Sprintf("#%d", r.Number)
	if p, err := s.Project(project); err == nil && p.Key != "" {
		ref = fmt.Sprintf("%s-%d", p.Key, r.Number)
	}
	title := []rune(r.Title)
	if len(title) > 60 {
		title = append(title[:59], '…')
	}
	n := Notification{Project: project, Number: r.Number}
	if threadInChinese(r) {
		n.Title = "在等 " + name
		n.Body = ref + " " + string(title) + "：这台 Mac 合盖或离线了，开盖或恢复联网后会自动继续。"
	} else {
		n.Title = "Waiting for " + name
		n.Body = ref + " " + string(title) + ": this Mac is asleep or offline. It continues automatically once the Mac is back."
	}
	return n
}
