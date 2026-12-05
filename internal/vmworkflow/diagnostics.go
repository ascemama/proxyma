package vmworkflow

import (
	"fmt"
	"strings"

	"proxyma/internal/clientcli"
)

const maxRemoteDiagnosticLength = 4096

type operationDiagnostic struct {
	Summary               string
	Stdout                string
	ExitStatus            *int
	Stderr                string
	Error                 string
	Truncated             bool
	ResultUsable          bool
	Classification        string
	RecommendedNextAction string
}

func operationDiagnostics(operation clientcli.Operation, task clientcli.TaskState, operationKind string) operationDiagnostic {
	diagnostic := operationDiagnostic{Classification: "missing_operation_result"}
	if operation.Result == nil {
		if operation.LastError != nil {
			diagnostic.Error = limitDiagnostic(operation.LastError.Message)
			diagnostic.Classification = "proxyma_submission_error"
		}
		diagnostic.RecommendedNextAction = recommendedNextAction(diagnostic.Classification)
		diagnostic.Summary = diagnosticSummary(task.FinalSummary, diagnostic)
		return diagnostic
	}

	result := operation.Result
	diagnostic.Truncated = result.Truncated || len(result.Stdout) > maxRemoteDiagnosticLength || len(result.Stderr) > maxRemoteDiagnosticLength || len(result.Error) > maxRemoteDiagnosticLength
	diagnostic.Stdout = limitDiagnostic(result.Stdout)
	if result.ExitStatus != nil {
		diagnostic.ExitStatus = result.ExitStatus
	}
	diagnostic.Stderr = limitDiagnostic(result.Stderr)
	diagnostic.Error = limitDiagnostic(result.Error)
	if result.ExitStatus != nil && *result.ExitStatus != 0 {
		if looksLikeTargetAccessError(result.Stderr, result.Error) {
			diagnostic.Classification = "target_access_error"
		} else if looksLikeRemoteSyntaxError(result.Stderr, result.Error) {
			diagnostic.Classification = "remote_syntax_error"
		} else {
			diagnostic.Classification = "remote_command_error"
		}
	} else if diagnostic.Error != "" {
		diagnostic.Classification = "proxyma_submission_error"
	} else if operationKind == "assessment" || operationKind == "verification" {
		diagnostic.ResultUsable = strings.TrimSpace(diagnostic.Stdout) != "" || strings.TrimSpace(task.FinalSummary) != ""
		if diagnostic.ResultUsable {
			diagnostic.Classification = "completed"
		} else {
			diagnostic.Classification = "operation_completed_without_result"
		}
	} else {
		diagnostic.ResultUsable = true
		diagnostic.Classification = "completed"
	}
	if diagnostic.Classification != "completed" && diagnostic.Classification != "operation_completed_without_result" {
		switch diagnostic.Classification {
		case "remote_syntax_error", "remote_command_error", "target_access_error":
			diagnostic.ResultUsable = diagnostic.ExitStatus != nil || diagnostic.Stdout != "" || diagnostic.Stderr != "" || diagnostic.Error != ""
		default:
			diagnostic.ResultUsable = false
		}
	}
	diagnostic.Summary = diagnosticSummary(task.FinalSummary, diagnostic)
	diagnostic.RecommendedNextAction = recommendedNextAction(diagnostic.Classification)
	return diagnostic
}

func recommendedNextAction(classification string) string {
	switch classification {
	case "completed":
		return "inspect the finding and complete the step with verification evidence"
	case "remote_syntax_error":
		return "inspect the command and diagnostic, then submit at most one corrected read-only assessment"
	case "remote_command_error", "target_access_error":
		return "inspect the operation result before deciding whether to retry or block"
	case "proxyma_submission_error", "missing_operation_result":
		return "wait for the next poll or inspect Proxyma reconciliation; do not classify this as a remote command failure"
	case "operation_completed_without_result":
		return "wait for the next poll or inspect Proxyma reconciliation; the operation completed without usable assessment output"
	default:
		return "inspect the operation diagnostics before taking the next workflow action"
	}
}

func diagnosticSummary(finalSummary string, diagnostic operationDiagnostic) string {
	parts := []string{}
	if strings.TrimSpace(finalSummary) != "" {
		parts = append(parts, limitDiagnostic(finalSummary))
	}
	if diagnostic.Stdout != "" {
		parts = append(parts, "stdout="+diagnostic.Stdout)
	}
	parts = append(parts, diagnostic.Classification)
	if diagnostic.ExitStatus != nil {
		parts = append(parts, fmt.Sprintf("exit_status=%v", diagnostic.ExitStatus))
	}
	if diagnostic.Error != "" {
		parts = append(parts, "error="+diagnostic.Error)
	}
	if diagnostic.Stderr != "" {
		parts = append(parts, "stderr="+diagnostic.Stderr)
	}
	return limitDiagnostic(strings.Join(parts, "; "))
}

func looksLikeRemoteSyntaxError(stderr, remoteError string) bool {
	value := strings.ToLower(stderr + "\n" + remoteError)
	for _, marker := range []string{"syntax error", "parse error", "unexpected token", "command not found", "not recognized as an internal or external command", "missing operand"} {
		if strings.Contains(value, marker) {
			return true
		}
	}
	return false
}

func looksLikeTargetAccessError(stderr, remoteError string) bool {
	value := strings.ToLower(stderr + "\n" + remoteError)
	for _, marker := range []string{"permission denied", "access denied", "authentication failed", "connection refused", "connection timed out", "could not resolve host", "no route to host"} {
		if strings.Contains(value, marker) {
			return true
		}
	}
	return false
}

func limitDiagnostic(value string) string {
	value = strings.TrimSpace(value)
	if len(value) <= maxRemoteDiagnosticLength {
		return value
	}
	return value[:maxRemoteDiagnosticLength] + "…"
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func nullableInt(value *int) any {
	if value == nil {
		return nil
	}
	return *value
}
