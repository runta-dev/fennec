package board

func requestForMobile(request Request) Request {
	if request.Messages != nil || request.RunningSince == nil {
		request.RunningSince = request.runningSince()
	}
	request.Runs = append([]Run(nil), request.Runs...)
	for index := range request.Runs {
		request.Runs[index].InputUIDs = nil
		request.Runs[index].InputAfter = 0
	}
	request.Messages = append([]Message(nil), request.Messages...)
	for index := range request.Messages {
		message := &request.Messages[index]
		message.Body, message.Attachments = presentPreviews(message.Body, message.Attachments, message.Previews)
		request.Messages[index].UID = ""
		request.Messages[index].RunID = ""
	}
	return request
}

func statusReceipt(request Request) Request {
	return Request{
		Number: request.Number, Title: request.Title, Status: request.Status,
		Author: request.Author, Created: request.Created, Updated: request.Updated,
		DoneAt: request.DoneAt, Failure: request.Failure, FailureCode: request.FailureCode, Closed: request.Closed,
		RunningSince: request.runningSince(),
	}
}
