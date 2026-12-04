package vmworkflow

import (
	"fmt"
	"strings"
)

// validateOperationPayload enforces the boundary between the remote command
// payload and the natural-language reasoning field. It deliberately rejects
// only unambiguous wrappers and prose markers; shell parsing belongs to the
// target environment and is therefore left to Proxyma.
func validateOperationPayload(payload string) error {
	trimmed := strings.TrimSpace(payload)
	if trimmed == "" {
		return fmt.Errorf("payload must contain a remote command, not an empty value")
	}
	if strings.HasPrefix(trimmed, "```") || strings.HasSuffix(trimmed, "```") {
		return fmt.Errorf("payload must contain remote shell syntax only; remove markdown fences")
	}
	lower := strings.ToLower(trimmed)
	for _, wrapper := range []string{"ssh ", "ssh\t", "winrm ", "winrm\t", "winrs ", "winrs\t"} {
		if strings.HasPrefix(lower, wrapper) {
			return fmt.Errorf("payload must be the remote command only; do not include the %q transport wrapper", strings.TrimSpace(wrapper))
		}
	}
	if strings.HasPrefix(lower, "command:") {
		return fmt.Errorf("payload must be remote shell syntax only; put the command description in reasoning")
	}
	for _, phrase := range []string{
		"for the specified finding",
		"return the command",
		"do not modify",
		"using read-only metadata commands",
		"using a read-only command",
		"inspect the file",
	} {
		if strings.Contains(lower, phrase) {
			return fmt.Errorf("payload appears to be a natural-language instruction; put the explanation in reasoning and submit the executable command")
		}
	}
	return nil
}
