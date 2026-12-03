package board

// Thread notices about a Mac the agent is waiting for (FEN-830), in the
// person's language. Allow-listed in cmd/check-english.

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
