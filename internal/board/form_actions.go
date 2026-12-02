package board

func (s Store) submitProposalAction(project string, message int, submission FormSubmission) (MainMessage, error) {
	if !validText(submission.Author, 80) || len(submission.Values) != 0 || len(submission.Secrets) != 0 {
		return MainMessage{}, ErrInvalid
	}
	decision := submission.Action
	if decision == "decline" {
		decision = DecideReject
	}
	return s.decideWatcher(project, message, decision, submission.Author, submission.Reason)
}

func (s Store) SubmitThreadAction(project string, number int, submission FormSubmission) (Request, error) {
	if submission.Action != "done" || len(submission.Values) != 0 || len(submission.Secrets) != 0 || submission.Reason != "" {
		return Request{}, ErrInvalid
	}
	return s.Stop(project, number, submission.Author, StopDone)
}
