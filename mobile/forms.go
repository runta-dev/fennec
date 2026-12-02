package fennecmobile

import "fennec/internal/formvault"

func SealFormSubmission(project string, message int, form, submission string) (string, error) {
	return formvault.SealSubmission(formvault.ClientPublicKey, project, message, form, submission)
}
