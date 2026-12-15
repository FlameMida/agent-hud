package cli

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/FlameMida/agent-hud/internal/domain/layout"
)

func hasJSONFlag(args []string) bool {
	for _, a := range args {
		if a == "--json" || a == "-json" || a == "--json=true" || a == "-json=true" {
			return true
		}
	}
	return false
}

func writeJSONError(stdout io.Writer, code, msg string) {
	if stdout == nil {
		return
	}
	payload := map[string]any{
		"ok":        false,
		"errorCode": code,
		"error":     layout.RedactText(msg),
	}
	enc, _ := json.Marshal(payload)
	_, _ = fmt.Fprintln(stdout, string(enc))
}
