package owner

func previewSchema() map[string]any {
	return map[string]any{"type": "array", "maxItems": 16, "description": "Registered preview refs; never put preview URLs/Markdown links in text.", "items": map[string]any{
		"type": "object", "required": []string{"session", "ref"}, "additionalProperties": false,
		"properties": map[string]any{"session": map[string]any{"type": "string"}, "ref": map[string]any{"type": "string"}, "title": map[string]any{"type": "string"}},
	}}
}
