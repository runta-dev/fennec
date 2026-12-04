package owner

func actionEntrySchema() map[string]any {
	return map[string]any{
		"type": "object", "additionalProperties": false,
		"description": "Login/QR/auth entry: one active computer_message ID or auth URL (server attaches confirmation in one latest message, retiring older ones; translate worker text).",
		"properties": map[string]any{
			"computer_message": map[string]any{"type": "integer", "minimum": 1},
			"url":              map[string]any{"type": "string"},
		},
	}
}
