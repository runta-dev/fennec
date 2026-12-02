package main

import (
	"encoding/json"
	"fmt"
	"strings"
)

func firstVisitFixture(data []byte, count int) ([]byte, error) {
	var document map[string]json.RawMessage
	if err := json.Unmarshal(data, &document); err != nil {
		return nil, err
	}
	var meta struct {
		Project string `json:"project"`
	}
	if err := json.Unmarshal(document["perf_guard"], &meta); err != nil {
		return nil, err
	}
	var responses map[string]json.RawMessage
	if err := json.Unmarshal(document["responses"], &responses); err != nil {
		return nil, err
	}
	var projects []map[string]any
	if err := json.Unmarshal(responses["/v1/projects"], &projects); err != nil {
		return nil, err
	}
	var original map[string]any
	for _, project := range projects {
		if project["id"] == meta.Project {
			original = project
		}
	}
	if original == nil {
		return nil, fmt.Errorf("missing first-visit source project %q", meta.Project)
	}
	for index := 0; index < count; index++ {
		id := fmt.Sprintf("perf-first-%d", index)
		for _, project := range projects {
			if project["id"] == id {
				return nil, fmt.Errorf("first-visit fixture collision: %s", id)
			}
		}
		clone := map[string]any{}
		for key, value := range original {
			clone[key] = value
		}
		clone["id"] = id
		projects = append(projects, clone)
		prefix := "/v1/projects/" + meta.Project
		for path, value := range responses {
			if path == prefix || strings.HasPrefix(path, prefix+"/") {
				responses["/v1/projects/"+id+strings.TrimPrefix(path, prefix)] = value
			}
		}
	}
	responses["/v1/projects"], _ = json.Marshal(projects)
	document["responses"], _ = json.Marshal(responses)
	return json.Marshal(document)
}
