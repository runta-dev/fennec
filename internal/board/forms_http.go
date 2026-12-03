package board

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
)

func (s Store) registerFormRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/projects/{id}/requests/{n}/secret-use", func(writer http.ResponseWriter, request *http.Request) {
		request.Body = http.MaxBytesReader(writer, request.Body, 4096)
		var input struct {
			Message                          int
			Field, Reference, Session, Agent string
		}
		number, err := strconv.Atoi(request.PathValue("n"))
		if err != nil || number < 1 || json.NewDecoder(request.Body).Decode(&input) != nil {
			writeError(writer, ErrInvalid)
			return
		}
		origin, err := s.Request(request.PathValue("id"), number)
		if err != nil {
			writeError(writer, err)
			return
		}
		if input.Session == "" || origin.Session != input.Session || origin.Agent != input.Agent {
			writeError(writer, ErrConflict)
			return
		}
		status, err := s.UseFormSecret(request.PathValue("id"), input.Message, input.Field, input.Reference, number, input.Session)
		if err != nil {
			writeError(writer, err)
			return
		}
		writer.Header().Set("Content-Type", "application/json")
		json.NewEncoder(writer).Encode(map[string]int{"status": status})
	})
	mux.HandleFunc("POST /v1/projects/{id}/requests/{n}/actions", func(writer http.ResponseWriter, request *http.Request) {
		request.Body = http.MaxBytesReader(writer, request.Body, 4096)
		var submission FormSubmission
		number, err := strconv.Atoi(request.PathValue("n"))
		if err != nil || number < 1 || json.NewDecoder(request.Body).Decode(&submission) != nil {
			writeError(writer, ErrInvalid)
			return
		}
		result, err := s.SubmitThreadAction(request.PathValue("id"), number, submission)
		if err != nil {
			writeError(writer, err)
			return
		}
		writer.Header().Set("Content-Type", "application/json")
		if request.URL.Query().Get("receipt") == "1" {
			json.NewEncoder(writer).Encode(statusReceipt(result))
			return
		}
		json.NewEncoder(writer).Encode(result)
	})
	mux.HandleFunc("POST /v1/projects/{id}/main/forms/{msg}", func(writer http.ResponseWriter, request *http.Request) {
		request.Body = http.MaxBytesReader(writer, request.Body, 512<<10)
		var submission FormSubmission
		id, err := strconv.Atoi(request.PathValue("msg"))
		if err != nil || id < 1 || json.NewDecoder(request.Body).Decode(&submission) != nil {
			writeError(writer, ErrInvalid)
			return
		}
		message, err := s.SubmitForm(request.PathValue("id"), id, submission)
		clear(submission.Secrets)
		if errors.Is(err, ErrConflict) || errors.Is(err, ErrDecided) {
			if channel, readErr := s.Main(request.PathValue("id")); readErr == nil {
				for _, current := range channel.Messages {
					if current.ID == id && current.Form != nil && current.Form.State != "pending" {
						message, err = current, nil
						break
					}
				}
			}
		}
		if err != nil {
			writeError(writer, err)
			return
		}
		writer.Header().Set("Content-Type", "application/json")
		json.NewEncoder(writer).Encode(message)
	})
	mux.HandleFunc("POST /v1/projects/{id}/requests/{n}/form", func(writer http.ResponseWriter, request *http.Request) {
		request.Body = http.MaxBytesReader(writer, request.Body, 64<<10)
		var input struct {
			Session, Agent, Question string
			Form                     MessageForm
			Previews                 []PreviewReference
		}
		number, err := strconv.Atoi(request.PathValue("n"))
		if err != nil || json.NewDecoder(request.Body).Decode(&input) != nil {
			writeError(writer, ErrInvalid)
			return
		}
		origin, err := s.Request(request.PathValue("id"), number)
		if err != nil {
			writeError(writer, err)
			return
		}
		if input.Session == "" || input.Session != origin.Session || input.Agent != origin.Agent {
			writeError(writer, ErrConflict)
			return
		}
		input.Form.Number, input.Form.Session = number, input.Session
		input.Form.Previews = append(input.Form.Previews, input.Previews...)
		message, err := s.PostForm(request.PathValue("id"), input.Question, input.Form)
		if err != nil {
			writeError(writer, err)
			return
		}
		writer.Header().Set("Content-Type", "application/json")
		json.NewEncoder(writer).Encode(message)
	})
}
