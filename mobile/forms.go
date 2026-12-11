package fennecmobile

import "fennec/internal/formvault"

func SealFormSubmission(workspace string, message int, form, submission string) (string, error) {
	return formvault.SealSubmission(formvault.ClientPublicKey, workspace, message, form, submission)
}
