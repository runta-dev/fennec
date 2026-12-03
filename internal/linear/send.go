package linear

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"
	"time"

	"fennec/internal/board"
	"fennec/internal/monitorutil"
)

type Draft struct {
	Action    string   `json:"action"`
	IssueID   string   `json:"issue_id,omitempty"`
	TeamID    string   `json:"team_id,omitempty"`
	ProjectID string   `json:"project_id,omitempty"`
	LabelIDs  []string `json:"label_ids,omitempty"`
	Title     string   `json:"title,omitempty"`
	Body      string   `json:"body"`
	Summary   string   `json:"summary,omitempty"`
}

var uuidPattern = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)

func newID() (string, error) {
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	random[6] = (random[6] & 0x0f) | 0x40
	random[8] = (random[8] & 0x3f) | 0x80
	text := hex.EncodeToString(random[:])
	return text[:8] + "-" + text[8:12] + "-" + text[12:16] + "-" + text[16:20] + "-" + text[20:], nil
}

func Sender(home string) monitorutil.OutboundSender {
	return monitorutil.OutboundSender{
		Draft: func(project string, fields map[string]string, text string) (monitorutil.OutboundDraft, error) {
			for key := range fields {
				switch key {
				case "action", "issue_id", "team_id", "project_id", "label_ids", "title":
				default:
					return monitorutil.OutboundDraft{}, errors.New("linear: unknown draft field")
				}
			}
			client, err := Load(ConfigPath(home))
			if err != nil {
				return monitorutil.OutboundDraft{}, err
			}
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			draft := Draft{Action: fields["action"], IssueID: fields["issue_id"], TeamID: fields["team_id"], ProjectID: fields["project_id"], Title: fields["title"], Body: text}
			if fields["label_ids"] != "" {
				draft.LabelIDs = strings.Split(fields["label_ids"], ",")
			}
			return client.prepare(ctx, project, draft)
		},
		Send: func(ctx context.Context, home, project, draft string) (string, error) {
			client, err := Load(ConfigPath(home))
			if err != nil {
				return "", err
			}
			var output bytes.Buffer
			err = client.Send(ctx, home, project, draft, &output)
			return output.String(), err
		},
	}
}

func (client *Client) prepare(ctx context.Context, project string, draft Draft) (monitorutil.OutboundDraft, error) {
	var out monitorutil.OutboundDraft
	if project == "" || strings.TrimSpace(draft.Body) == "" {
		return out, errors.New("linear draft: project and body are required")
	}
	identity, err := client.Viewer(ctx)
	if err != nil {
		return out, err
	}
	out = monitorutil.OutboundDraft{Service: "linear", Project: project, Text: draft.Body, Target: map[string]string{"action": draft.Action, "user": identity.ID, "organization": identity.Organization.ID}, Fields: []monitorutil.OutboundField{{Key: "From", Value: identity.Name}, {Key: "Workspace", Value: identity.Organization.Name}}}
	switch draft.Action {
	case "comment":
		if !uuidPattern.MatchString(draft.IssueID) || draft.TeamID != "" || draft.ProjectID != "" || draft.Title != "" || len(draft.LabelIDs) != 0 {
			return out, errors.New("linear draft: comment requires only issue_id and body")
		}
		var result struct {
			Issue *issue `json:"issue"`
		}
		if err := client.call(ctx, `query($id:String!){issue(id:$id){id identifier title url}}`, map[string]string{"id": draft.IssueID}, &result); err != nil {
			return out, err
		}
		if result.Issue == nil {
			return out, errors.New("linear: issue not found")
		}
		out.Target["issue_id"] = draft.IssueID
		out.Fields = append(out.Fields, monitorutil.OutboundField{Key: "Issue", Value: result.Issue.Identifier + " · " + result.Issue.Title}, monitorutil.OutboundField{Key: "Link", Value: result.Issue.URL})
	case "issue":
		if !uuidPattern.MatchString(draft.TeamID) || strings.TrimSpace(draft.Title) == "" || draft.IssueID != "" || strings.ContainsAny(draft.Title, "\r\n") || len([]rune(draft.Title)) > 200 {
			return out, errors.New("linear draft: issue requires team_id, a one-line title of at most 200 characters, and body")
		}
		if err := client.validateScope(ctx, draft.TeamID, draft.ProjectID); err != nil {
			return out, err
		}
		var result struct {
			Team struct {
				Name string `json:"name"`
				Key  string `json:"key"`
			} `json:"team"`
		}
		if err := client.call(ctx, `query($id:String!){team(id:$id){name key}}`, map[string]string{"id": draft.TeamID}, &result); err != nil {
			return out, err
		}
		out.Target["team_id"], out.Target["title"], out.Target["project_id"], out.Target["label_ids"] = draft.TeamID, draft.Title, draft.ProjectID, strings.Join(draft.LabelIDs, ",")
		out.Fields = append(out.Fields, monitorutil.OutboundField{Key: "Team", Value: result.Team.Name + " (" + result.Team.Key + ")"}, monitorutil.OutboundField{Key: "Title", Value: draft.Title}, monitorutil.OutboundField{Key: "Project", Value: draft.ProjectID}, monitorutil.OutboundField{Key: "Labels", Value: strings.Join(draft.LabelIDs, ", ")})
	default:
		return out, errors.New("linear draft: action must be comment or issue")
	}
	identifier, err := newID()
	out.Target["mutation_id"] = identifier
	return out, err
}

func (client *Client) Draft(ctx context.Context, home, project string, input io.Reader, output io.Writer) error {
	var draft Draft
	decoder := json.NewDecoder(io.LimitReader(input, 64<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&draft); err != nil {
		return errors.New("linear draft: invalid JSON")
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return errors.New("linear draft: expected one JSON object")
	}
	out, err := client.prepare(ctx, project, draft)
	if err != nil {
		return err
	}
	summary := draft.Summary
	if summary == "" {
		summary = "Send this " + draft.Action + " to Linear?"
	}
	out, err = monitorutil.PrepareOutbound(board.Store{Home: home, Role: "cloud"}, home, out, summary)
	if err != nil {
		return err
	}
	return json.NewEncoder(output).Encode(map[string]any{"draft": out.ID, "approval_message": out.Message, "status": "awaiting_approval"})
}

func (client *Client) Send(ctx context.Context, home, project, id string, output io.Writer) error {
	saved, err := monitorutil.LoadOutbound(home, project, id)
	if err != nil {
		return err
	}
	if saved.Service != "linear" || saved.Project != project {
		return errors.New("linear: wrong draft service or project")
	}
	if saved.Sent != nil {
		return json.NewEncoder(output).Encode(map[string]any{"status": "sent", "url": saved.Result})
	}
	identity, err := client.Viewer(ctx)
	if err != nil {
		return err
	}
	if identity.ID != saved.Target["user"] || identity.Organization.ID != saved.Target["organization"] {
		return errors.New("linear: connected account changed; create a new draft for approval")
	}
	saved, err = monitorutil.ClaimOutbound(board.Store{Home: home, Role: "cloud"}, home, project, id)
	if err != nil {
		return err
	}
	var result struct {
		CommentCreate struct {
			Success bool `json:"success"`
			Comment struct {
				URL string `json:"url"`
			} `json:"comment"`
		} `json:"commentCreate"`
		IssueCreate struct {
			Success bool `json:"success"`
			Issue   struct {
				URL string `json:"url"`
			} `json:"issue"`
		} `json:"issueCreate"`
	}
	link := ""
	switch saved.Target["action"] {
	case "comment":
		err = client.call(ctx, `mutation($input:CommentCreateInput!){commentCreate(input:$input){success comment{url}}}`, map[string]any{"input": map[string]any{"id": saved.Target["mutation_id"], "issueId": saved.Target["issue_id"], "body": saved.Text}}, &result)
		if err == nil && !result.CommentCreate.Success {
			err = errors.New("linear: comment was not confirmed")
		}
		link = result.CommentCreate.Comment.URL
	case "issue":
		input := map[string]any{"id": saved.Target["mutation_id"], "teamId": saved.Target["team_id"], "title": saved.Target["title"], "description": saved.Text}
		if saved.Target["project_id"] != "" {
			input["projectId"] = saved.Target["project_id"]
		}
		if saved.Target["label_ids"] != "" {
			input["labelIds"] = strings.Split(saved.Target["label_ids"], ",")
		}
		err = client.call(ctx, `mutation($input:IssueCreateInput!){issueCreate(input:$input){success issue{url}}}`, map[string]any{"input": input}, &result)
		if err == nil && !result.IssueCreate.Success {
			err = errors.New("linear: issue was not confirmed")
		}
		link = result.IssueCreate.Issue.URL
	default:
		return errors.New("linear: invalid draft action")
	}
	if err != nil {
		return err
	}
	if err := monitorutil.FinishOutbound(home, saved, link, nil); err != nil {
		return err
	}
	return json.NewEncoder(output).Encode(map[string]any{"status": "sent", "url": link})
}
