package cli

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"strconv"
	"time"

	"fennec/internal/diagnose"
	"fennec/internal/wrapped"
)

const diagnoseUsage = "usage: fen diagnose [--year <yyyy>] [--json] [--show-names]"

// diagnoseCommand reads this computer's agent logs (metadata only, like fen
// wrapped), names the biggest pain and proposes one project to hand to
// Fennec. It never calls the network, Fennec or an agent CLI. Folders show
// as short hashes unless --show-names is given, and never as full paths.
func diagnoseCommand(arguments []string, output io.Writer) error {
	year := time.Now().Year()
	asJSON, names := false, false
	for i := 0; i < len(arguments); i++ {
		switch arguments[i] {
		case "--json":
			asJSON = true
		case "--show-names":
			names = true
		case "--year":
			if i+1 == len(arguments) {
				return errors.New(diagnoseUsage)
			}
			i++
			y, err := strconv.Atoi(arguments[i])
			if err != nil || y < 2000 || y > 9999 {
				return errors.New(diagnoseUsage)
			}
			year = y
		default:
			return errors.New(diagnoseUsage)
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	sessions := wrapped.CollectSessions(home, wrapped.SessionOptions{Year: year, Location: time.Local, FolderNames: names})
	result := diagnose.Diagnose(sessions, diagnose.Options{Location: time.Local, ShowNames: names})
	if asJSON {
		encoder := json.NewEncoder(output)
		encoder.SetIndent("", "  ")
		return encoder.Encode(result)
	}
	_, err = io.WriteString(output, diagnose.Text(result))
	return err
}
