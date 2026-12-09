package cli

import "encoding/json"

// Refresh an early empty/error snapshot after setup has finished. A failed
// refresh preserves the previous evidence instead of inventing an empty list.
func refreshPreparedCatalog(event map[string]string, read func() (json.RawMessage, error)) []string {
	if event == nil || (event["models"] != "[]" && event["models"] != "null" && event["error"] == "") {
		return nil
	}
	raw, err := read()
	var models []string
	if err != nil || json.Unmarshal(raw, &models) != nil {
		return nil
	}
	data, _ := json.Marshal(models)
	event["models"] = string(data)
	delete(event, "error")
	return models
}
