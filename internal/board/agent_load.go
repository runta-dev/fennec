package board

import "time"

type AgentLoad struct {
	Running     int
	LastStarted time.Time
}

func (s Store) agentLoads() (map[string]AgentLoad, error) {
	projects, err := s.Projects()
	if err != nil {
		return nil, err
	}
	loads := map[string]AgentLoad{}
	for _, project := range projects {
		requests, err := s.RequestsReadOnly(project.ID)
		if err != nil {
			return nil, err
		}
		for _, request := range requests {
			for _, run := range request.Runs {
				load := loads[run.Agent]
				if run.Started.After(load.LastStarted) {
					load.LastStarted = run.Started
					loads[run.Agent] = load
				}
			}
			if request.Status != Working {
				continue
			}
			agent := request.Agent
			if len(request.Runs) > 0 {
				run := request.Runs[len(request.Runs)-1]
				if run.Finished != nil || (run.State != "starting" && run.State != "running") {
					continue
				}
				agent = run.Agent
			}
			load := loads[agent]
			load.Running++
			loads[agent] = load
		}
	}
	return loads, nil
}
