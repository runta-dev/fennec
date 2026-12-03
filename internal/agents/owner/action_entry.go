package owner

func actionEntrySchema() map[string]any {
	return map[string]any{
		"type": "object", "additionalProperties": false,
		"description": "Required for login, QR scan or authorization requests. Supply exactly one active computer_message ID in this project's channel or an authorization URL. The server combines the screen and confirmation in one latest message and retires its older presentation. Do not post another request referring to it. Use the person's language, translating worker text before asking.",
		"properties": map[string]any{
			"computer_message": map[string]any{"type": "integer", "minimum": 1},
			"url":              map[string]any{"type": "string"},
		},
	}
}
