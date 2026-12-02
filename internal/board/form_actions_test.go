package board

import (
	"errors"
	"testing"
)

func TestLegacyDecisionAcceptsFormSubmission(t *testing.T) {
	store := testStore(t)
	project, request := needsYouRequest(t, store, "Approve the plan?")
	message, err := store.PostDecision(project.ID, request.Number, "Approve the plan?", Decision{Reply: "Approved plan."}, 0)
	if err != nil {
		t.Fatal(err)
	}
	out, err := store.SubmitForm(project.ID, message.ID, FormSubmission{Action: "approve", Author: "person"})
	if err != nil {
		t.Fatal(err)
	}
	if out.Form != nil || out.Proposal.State != ProposalApproved {
		t.Fatal("legacy representation changed")
	}
	request, err = store.Request(project.ID, request.Number)
	if err != nil {
		t.Fatal(err)
	}
	if request.Messages[len(request.Messages)-1].Body != "Approved plan." {
		t.Fatal("legacy reply changed")
	}
}

func TestLegacyDecisionDeclineKeepsExistingBehavior(t *testing.T) {
	store := testStore(t)
	project, request := needsYouRequest(t, store, "Approve the plan?")
	message, err := store.PostDecision(project.ID, request.Number, "Approve the plan?", Decision{Reply: "Approved plan."}, 0)
	if err != nil {
		t.Fatal(err)
	}
	out, err := store.SubmitForm(project.ID, message.ID, FormSubmission{Action: "decline", Author: "person"})
	if err != nil {
		t.Fatal(err)
	}
	if out.Form != nil || out.Proposal.State != ProposalRejected {
		t.Fatal("legacy decline changed")
	}
	after, err := store.Request(project.ID, request.Number)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Messages) != len(request.Messages) {
		t.Fatal("decline unexpectedly answered thread")
	}
}

func TestMarkDoneUsesSemanticAction(t *testing.T) {
	store := testStore(t)
	project, request := needsYouRequest(t, store, "Finished")
	if _, err := store.SubmitThreadAction(project.ID, request.Number, FormSubmission{Action: "approve"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("accepted approval as completion: %v", err)
	}
	out, err := store.SubmitThreadAction(project.ID, request.Number, FormSubmission{Action: "done"})
	if err != nil {
		t.Fatal(err)
	}
	if out.Status != Resolved {
		t.Fatalf("status: %s", out.Status)
	}
	if _, err := store.SubmitThreadAction(project.ID, request.Number, FormSubmission{Action: "done"}); err != nil {
		t.Fatal("old idempotent completion changed", err)
	}
}
