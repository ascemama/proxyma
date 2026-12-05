package vmworkflow

import (
	"context"
	"strings"
	"testing"
	"time"

	"proxyma/internal/clientcli"
)

func TestOperationDiagnosticsClassifiesRemoteSyntaxFailure(t *testing.T) {
	exitStatus := 2
	diagnostic := operationDiagnostics(clientcli.Operation{
		Result: &clientcli.Result{ExitStatus: &exitStatus, Stderr: "bash: syntax error near unexpected token `|`\n", Truncated: true},
	}, clientcli.TaskState{}, "assessment")
	if diagnostic.Classification != "remote_syntax_error" {
		t.Fatalf("classification=%q", diagnostic.Classification)
	}
	if diagnostic.ExitStatus == nil || *diagnostic.ExitStatus != 2 || diagnostic.Stderr == "" || !diagnostic.Truncated || diagnostic.Summary == "" {
		t.Fatalf("diagnostic=%#v", diagnostic)
	}
}

func TestOperationDiagnosticsClassifiesMissingAndProxymaFailures(t *testing.T) {
	missing := operationDiagnostics(clientcli.Operation{}, clientcli.TaskState{}, "assessment")
	if missing.Classification != "missing_operation_result" || missing.Summary == "" {
		t.Fatalf("missing=%#v", missing)
	}

	proxyma := operationDiagnostics(clientcli.Operation{LastError: &clientcli.SafeError{Message: "Proxyma rejected command submission"}}, clientcli.TaskState{}, "assessment")
	if proxyma.Classification != "proxyma_submission_error" || proxyma.Error == "" || proxyma.ResultUsable {
		t.Fatalf("proxyma=%#v", proxyma)
	}
}

func TestOperationDiagnosticsClassifiesTargetAccessFailure(t *testing.T) {
	exitStatus := 255
	diagnostic := operationDiagnostics(clientcli.Operation{
		Result: &clientcli.Result{ExitStatus: &exitStatus, Stderr: "Permission denied (publickey)."},
	}, clientcli.TaskState{}, "assessment")
	if diagnostic.Classification != "target_access_error" {
		t.Fatalf("classification=%q", diagnostic.Classification)
	}
}

func TestOperationDiagnosticsRequiresOutputForAssessmentAndAllowsSilentRemediation(t *testing.T) {
	exitStatus := 0
	missing := operationDiagnostics(clientcli.Operation{Result: &clientcli.Result{ExitStatus: &exitStatus}}, clientcli.TaskState{}, "assessment")
	if missing.Classification != "operation_completed_without_result" || missing.ResultUsable {
		t.Fatalf("missing assessment=%#v", missing)
	}
	remediation := operationDiagnostics(clientcli.Operation{Result: &clientcli.Result{ExitStatus: &exitStatus}}, clientcli.TaskState{}, "remediation")
	if remediation.Classification != "completed" || !remediation.ResultUsable {
		t.Fatalf("silent remediation=%#v", remediation)
	}
	usable := operationDiagnostics(clientcli.Operation{Result: &clientcli.Result{Stdout: "uid=0 gid=0\n", ExitStatus: &exitStatus}}, clientcli.TaskState{}, "verification")
	if usable.Classification != "completed" || !usable.ResultUsable || usable.Stdout == "" || !strings.Contains(usable.Summary, "stdout=uid=0 gid=0") {
		t.Fatalf("usable verification=%#v", usable)
	}
}

func TestInspectOperationExposesSubmittedPayloadAndDiagnostics(t *testing.T) {
	db := testDatabase(t)
	importVulnerabilityFixture(t, db)
	var findingKey string
	if err := db.DB.QueryRow(`SELECT finding_key FROM findings LIMIT 1`).Scan(&findingKey); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`INSERT INTO finding_operations(operation_id, finding_key, operation_kind, operation_status, submitted_payload, canonical_command, payload_kind, remote_stdout, result_usable, remote_exit_status, remote_stderr, remote_result_truncated, diagnostic_classification) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, "operation-1", findingKey, "assessment", "failed", "stat /etc/example", "ssh {user}@example stat /etc/example", "posix_shell", "uid=0", 1, 2, "syntax error", 1, "remote_syntax_error"); err != nil {
		t.Fatal(err)
	}
	data, err := NewService(db, nil).InspectOperation(context.Background(), "operation-1")
	if err != nil {
		t.Fatal(err)
	}
	diagnostics, ok := data["diagnostics"].(OperationDiagnostics)
	if !ok || diagnostics.SubmittedPayload != "stat /etc/example" || diagnostics.CanonicalCommand == "" || diagnostics.PayloadKind != "posix_shell" || diagnostics.RemoteStdout != "uid=0" || !diagnostics.ResultUsable || diagnostics.RemoteExitStatus == nil || *diagnostics.RemoteExitStatus != 2 || diagnostics.RemoteStderr != "syntax error" || !diagnostics.ResultTruncated || diagnostics.DiagnosticClass != "remote_syntax_error" {
		t.Fatalf("operation data=%#v", data)
	}
}

func TestReconcileTaskPersistsRemoteFailureDiagnostics(t *testing.T) {
	db := testDatabase(t)
	importVulnerabilityFixture(t, db)
	var findingKey string
	if err := db.DB.QueryRow(`SELECT finding_key FROM findings LIMIT 1`).Scan(&findingKey); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`INSERT INTO finding_operations(operation_id, finding_key, operation_kind, operation_status, submitted_at) VALUES (?, ?, ?, ?, ?)`, "workflow-op", findingKey, "assessment", "waiting_proxyma", time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	exitStatus := 2
	service := NewService(db, nil)
	service.reconcileTask(context.Background(), clientcli.TaskState{
		Status: "blocked",
		Operations: []clientcli.Operation{{
			Phase:    "blocked",
			Result:   &clientcli.Result{ExitStatus: &exitStatus, Stderr: "syntax error near unexpected token"},
			Metadata: map[string]any{"proxyma_client_vm_workflow_operation_id": "workflow-op"},
		}},
	})
	var status, summary, stderr, classification string
	var storedExit int
	if err := db.DB.QueryRow(`SELECT operation_status, safe_result_summary, remote_exit_status, remote_stderr, diagnostic_classification FROM finding_operations WHERE operation_id=?`, "workflow-op").Scan(&status, &summary, &storedExit, &stderr, &classification); err != nil {
		t.Fatal(err)
	}
	if status != "failed" || summary == "" || storedExit != 2 || stderr == "" || classification != "remote_syntax_error" {
		t.Fatalf("status=%q summary=%q exit=%d stderr=%q classification=%q", status, summary, storedExit, stderr, classification)
	}
}
