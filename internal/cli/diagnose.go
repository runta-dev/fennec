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

const diagnoseUsage = "usage: fen diagnose [--year <yyyy>] [--json] [--show-names] [--fennec] [--agent-prompt | --paste]"

// diagnoseCommand reads this computer's agent logs (metadata only, like fen
// wrapped), names the biggest pain and what the person can change. It never
// calls the network, Fennec or an agent CLI. Folders show as short hashes
// unless --show-names, and never as full paths. --fennec adds a Fennec
// hand-off; --agent-prompt prints a prompt for the person's own agent;
// --paste reads that agent's answer block from stdin.
func diagnoseCommand(arguments []string, output io.Writer) error {
	year := time.Now().Year()
	asJSON, names, fennec, prompt, paste := false, false, false, false, false
	for i := 0; i < len(arguments); i++ {
		switch arguments[i] {
		case "--json":
			asJSON = true
		case "--show-names":
			names = true
		case "--fennec":
			fennec = true
		case "--agent-prompt":
			prompt = true
		case "--paste":
			paste = true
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
	if prompt && paste {
		return errors.New(diagnoseUsage)
	}
	write := func(v any, text string) error {
		if asJSON {
			encoder := json.NewEncoder(output)
			encoder.SetIndent("", "  ")
			return encoder.Encode(v)
		}
		_, err := io.WriteString(output, text)
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	sessions := wrapped.CollectSessions(home, wrapped.SessionOptions{Year: year, Location: time.Local, FolderNames: names})
	result := diagnose.Diagnose(sessions, diagnose.Options{Location: time.Local, ShowNames: names, Fennec: fennec})
	switch {
	case prompt:
		_, err = io.WriteString(output, diagnose.AgentPrompt(result))
		return err
	case paste:
		raw, err := io.ReadAll(io.LimitReader(os.Stdin, 64<<10))
		if err != nil {
			return err
		}
		cats, err := diagnose.ParsePaste(string(raw))
		if err != nil {
			return err
		}
		cats = diagnose.MapPaste(cats, fennec, diagnose.MainAgent(result))
		return write(cats, diagnose.PasteText(cats))
	}
	return write(result, diagnose.Text(result))
}
