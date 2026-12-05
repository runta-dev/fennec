package board

import "path/filepath"

func (s Store) DeletedSession(project string, number int, session, location string) (bool, error) {
	entry, err := s.summaryEntryIncludingDeleted(project, number)
	if err != nil {
		return false, err
	}
	owner, err := s.projectFile(filepath.Join(s.projectDir(project), "project.json"))
	if err != nil {
		return false, err
	}
	if !owner.Deleted && !entry.deleted {
		return false, nil
	}
	for _, run := range entry.sum().Runs {
		if session != "" && run.Session == session && run.Location == location {
			return true, nil
		}
	}
	return false, nil
}
