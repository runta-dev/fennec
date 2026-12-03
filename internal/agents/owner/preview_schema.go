package owner

func previewSchema() map[string]any {
	return map[string]any{"type": "array", "maxItems": 16, "description": "Preview attachments returned by the preview registration command. Put references here, never URLs or Markdown links in the question/text.", "items": map[string]any{
		"type": "object", "required": []string{"session", "ref"}, "additionalProperties": false,
		"properties": map[string]any{"session": map[string]any{"type": "string"}, "ref": map[string]any{"type": "string"}, "title": map[string]any{"type": "string"}},
	}}
}
