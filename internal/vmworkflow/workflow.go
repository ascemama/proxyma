package vmworkflow

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"proxyma/internal/clientcli"
)

func (s *Service) Step(ctx context.Context, action, stepID, summary, evidence, worker string) (Step, error) {
	if strings.TrimSpace(stepID) == "" {
		return Step{}, cliErr("invalid_input", "step_id is required", false)
	}
	worker = strings.TrimSpace(worker)
	if worker == "" {
		return Step{}, cliErr("invalid_input", "worker-id is required for step changes", false)
	}
	now := s.now().Format(time.RFC3339Nano)
	tx, err := s.DB.DB.BeginTx(ctx, nil)
	if err != nil {
		return Step{}, err
	}
	defer tx.Rollback()
	var step Step
	var started, completed sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT step_id, plan_id, ordinal, kind, description, status, COALESCE(operation_id,''), COALESCE(result_summary,''), COALESCE(verification_evidence,''), started_at, completed_at FROM remediation_steps WHERE step_id=?`, stepID).Scan(&step.StepID, &step.PlanID, &step.Ordinal, &step.Kind, &step.Description, &step.Status, &step.OperationID, &step.ResultSummary, &step.VerificationEvidence, &started, &completed)
	if errors.Is(err, sql.ErrNoRows) {
		return Step{}, cliErr("not_found", "step was not found", false)
	}
	if err != nil {
		return Step{}, err
	}
	var findingKey string
	var leaseExpires sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT f.finding_key, f.lease_expires_at FROM findings f JOIN remediation_plans p ON p.finding_key=f.finding_key WHERE p.plan_id=?`, step.PlanID).Scan(&findingKey, &leaseExpires); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Step{}, cliErr("not_found", "finding for the step was not found", false)
		}
		return Step{}, err
	}
	var leaseOwner string
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(lease_owner,'') FROM findings WHERE finding_key=?`, findingKey).Scan(&leaseOwner); err != nil {
		return Step{}, err
	}
	if leaseOwner != worker || !leaseActive(leaseExpires.String, s.now()) {
		_ = tx.Rollback()
		return Step{}, s.leaseConflict(ctx, findingKey, worker, "reclaim the expired finding lease before changing the step")
	}
	status := step.Status
	switch action {
	case "start":
		if step.Status != "pending" && step.Status != "blocked" {
			return Step{}, cliErr("invalid_transition", "only pending or blocked steps can start", false)
		}
		status = "running"
	case "complete":
		if step.Status != "running" {
			return Step{}, cliErr("invalid_transition", "only running steps can complete", false)
		}
		if strings.TrimSpace(summary) == "" || strings.TrimSpace(evidence) == "" {
			return Step{}, cliErr("invalid_input", "completed steps require result_summary and verification_evidence", false)
		}
		if step.OperationID != "" {
			var operationStatus, operationSummary, diagnosticClass string
			if err := tx.QueryRowContext(ctx, `SELECT operation_status, COALESCE(safe_result_summary,''), COALESCE(diagnostic_classification,'') FROM finding_operations WHERE operation_id=?`, step.OperationID).Scan(&operationStatus, &operationSummary, &diagnosticClass); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return Step{}, cliErr("step_operation_incomplete", "step cannot complete because its linked operation was not found", true)
				}
				return Step{}, err
			}
			if operationStatus != "completed" || strings.TrimSpace(operationSummary) == "" || diagnosticClass != "completed" {
				return Step{}, cliErrDetails("step_operation_incomplete", "step cannot complete until its linked operation has a usable completed result", true, map[string]any{"operation_id": step.OperationID, "operation_status": operationStatus, "diagnostic_classification": diagnosticClass, "recommended_next_action": "inspect the operation before completing this step"})
			}
		}
		status = "completed"
	case "block":
		if step.Status != "running" && step.Status != "pending" {
			return Step{}, cliErr("invalid_transition", "only pending or running steps can block", false)
		}
		if strings.TrimSpace(summary) == "" {
			return Step{}, cliErr("invalid_input", "blocked steps require a result summary", false)
		}
		if step.OperationID != "" {
			var operationStatus, diagnosticClass string
			err := tx.QueryRowContext(ctx, `SELECT operation_status, COALESCE(diagnostic_classification,'') FROM finding_operations WHERE operation_id=?`, step.OperationID).Scan(&operationStatus, &diagnosticClass)
			if err == nil && (operationStatus == "prepared" || operationStatus == "submitting" || operationStatus == "submission_unknown" || operationStatus == "submitted" || operationStatus == "waiting_proxyma" || diagnosticClass == "proxyma_submission_error" || diagnosticClass == "missing_operation_result" || diagnosticClass == "operation_completed_without_result") {
				return Step{}, cliErrDetails("step_block_pending_operation", "the step cannot be blocked while its operation is pending or lacks a usable result", true, map[string]any{"operation_id": step.OperationID, "operation_status": operationStatus, "diagnostic_classification": diagnosticClass, "recommended_next_action": "wait for the next poll or run pulse before blocking the step"})
			}
		}
		status = "blocked"
	case "skip":
		if step.Status == "completed" {
			return Step{}, cliErr("invalid_transition", "completed steps cannot be skipped", false)
		}
		status = "skipped"
	default:
		return Step{}, cliErr("invalid_input", "unknown step action", false)
	}
	startedValue := started.String
	completedValue := completed.String
	if action == "start" && startedValue == "" {
		startedValue = now
	}
	if status == "completed" || status == "skipped" {
		completedValue = now
	}
	if _, err := tx.ExecContext(ctx, `UPDATE remediation_steps SET status=?, result_summary=CASE WHEN ?='' THEN result_summary ELSE ? END, verification_evidence=CASE WHEN ?='' THEN verification_evidence ELSE ? END, started_at=NULLIF(?, ''), completed_at=NULLIF(?, '') WHERE step_id=?`, status, summary, summary, evidence, evidence, startedValue, completedValue, stepID); err != nil {
		return Step{}, err
	}
	nextStatus := "in_progress"
	if status == "blocked" {
		nextStatus = "blocked"
	}
	findingUpdate := `UPDATE findings SET workflow_status=?, current_step_id=?, updated_at=? WHERE finding_key=?`
	var findingArgs []any = []any{nextStatus, stepID, now, findingKey}
	if status == "blocked" {
		findingUpdate = `UPDATE findings SET workflow_status=?, current_step_id=?, lease_owner=NULL, lease_expires_at=NULL, updated_at=? WHERE finding_key=?`
		findingArgs = []any{nextStatus, stepID, now, findingKey}
	}
	if _, err := tx.ExecContext(ctx, findingUpdate, findingArgs...); err != nil {
		return Step{}, err
	}
	planStatus := "active"
	if status == "blocked" {
		planStatus = "blocked"
	} else {
		var incomplete int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM remediation_steps WHERE plan_id=? AND status NOT IN ('completed','skipped')`, step.PlanID).Scan(&incomplete); err != nil {
			return Step{}, err
		}
		if incomplete == 0 {
			planStatus = "completed"
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE remediation_plans SET status=?, updated_at=? WHERE plan_id=?`, planStatus, now, step.PlanID); err != nil {
		return Step{}, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO finding_events(finding_key, plan_id, step_id, event_type, message, created_at) VALUES (?, ?, ?, ?, ?, ?)`, findingKey, step.PlanID, stepID, "step_"+action, summary, now); err != nil {
		return Step{}, err
	}
	if err := tx.Commit(); err != nil {
		return Step{}, err
	}
	result, err := s.loadStep(ctx, stepID)
	if err != nil {
		return Step{}, err
	}
	if status == "blocked" {
		result.FindingStatus = "blocked"
		result.PlanStatus = "blocked"
		result.LeaseReleased = true
	}
	return result, nil
}

func (s *Service) loadStep(ctx context.Context, id string) (Step, error) {
	var step Step
	var summary, evidence sql.NullString
	err := s.DB.DB.QueryRowContext(ctx, `SELECT step_id, plan_id, ordinal, kind, description, status, COALESCE(operation_id,''), COALESCE(result_summary,''), COALESCE(verification_evidence,'') FROM remediation_steps WHERE step_id=?`, id).Scan(&step.StepID, &step.PlanID, &step.Ordinal, &step.Kind, &step.Description, &step.Status, &step.OperationID, &summary, &evidence)
	if errors.Is(err, sql.ErrNoRows) {
		return Step{}, cliErr("not_found", "step was not found", false)
	}
	step.ResultSummary = summary.String
	step.VerificationEvidence = evidence.String
	return step, err
}

func (s *Service) FindingTransition(ctx context.Context, key, target, reason, next, worker string) error {
	allowed := map[string]bool{"resolve": true, "block": true, "unsupported": true, "fail": true, "requeue": true}
	if !allowed[target] {
		return cliErr("invalid_input", "unsupported finding transition", false)
	}
	current, err := s.ShowFinding(ctx, key)
	if err != nil {
		return err
	}
	if target == "block" && current.WorkflowStatus == "blocked" {
		return cliErrDetails("finding_already_blocked", "finding is already blocked and its lease was released by the step transition", false, map[string]any{"workflow_status": current.WorkflowStatus, "recommended_next_action": "do not issue another finding block or lease-release; requeue the finding explicitly if it should be retried"})
	}
	if target == "resolve" && (current.WorkflowStatus == "blocked" || current.WorkflowStatus == "unsupported" || current.WorkflowStatus == "failed") {
		return cliErr("invalid_transition", "blocked or failed findings must be requeued before resolution", false)
	}
	if target == "resolve" {
		if strings.TrimSpace(worker) == "" || current.LeaseOwner != worker || current.LeaseExpiresAt == nil || !current.LeaseExpiresAt.After(s.now()) {
			return s.leaseConflict(ctx, key, worker, "inspect the finding and reclaim the lease before resolving it")
		}
		var steps, pending, verified int
		if current.PlanID == "" {
			return cliErr("invalid_transition", "finding requires completed remediation and verification evidence before resolution", false)
		}
		var planStatus string
		if err := s.DB.DB.QueryRowContext(ctx, `SELECT p.status, COUNT(s.step_id), COALESCE(SUM(CASE WHEN s.status IN ('pending','running') THEN 1 ELSE 0 END), 0), COALESCE(SUM(CASE WHEN s.status='completed' AND TRIM(COALESCE(s.verification_evidence,''))<>'' THEN 1 ELSE 0 END), 0) FROM remediation_plans p LEFT JOIN remediation_steps s ON s.plan_id=p.plan_id WHERE p.plan_id=? GROUP BY p.status`, current.PlanID).Scan(&planStatus, &steps, &pending, &verified); err != nil {
			return err
		}
		if current.PlanID == "" || (planStatus != "active" && planStatus != "completed") || steps == 0 || pending > 0 || verified == 0 {
			return cliErr("invalid_transition", "finding requires completed remediation and verification evidence before resolution", false)
		}
	}
	if target != "requeue" && target != "resolve" {
		if strings.TrimSpace(worker) == "" || current.LeaseOwner != worker || current.LeaseExpiresAt == nil || !current.LeaseExpiresAt.After(s.now()) {
			return s.leaseConflict(ctx, key, worker, "inspect the finding and reclaim the lease before changing it")
		}
	}
	if target == "requeue" && current.LeaseOwner != "" && (strings.TrimSpace(worker) == "" || current.LeaseOwner != worker) {
		return s.leaseConflict(ctx, key, worker, "wait for the lease to expire or ask its owner to requeue the finding")
	}
	if target == "requeue" {
		var operationID, operationStatus string
		if err := s.DB.DB.QueryRowContext(ctx, `SELECT operation_id, operation_status FROM finding_operations WHERE finding_key=? AND operation_status IN ('prepared','submitting','submission_unknown','submitted','waiting_proxyma') ORDER BY COALESCE(submitted_at,'') DESC, operation_id DESC LIMIT 1`, key).Scan(&operationID, &operationStatus); err == nil {
			return cliErrDetails("operation_pending", "a finding with an active operation cannot be requeued", true, map[string]any{"operation_id": operationID, "operation_status": operationStatus, "workflow_status": current.WorkflowStatus, "recommended_next_action": "keep the finding in its retryable state and pulse the existing operation"})
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	if target != "requeue" && strings.TrimSpace(reason) == "" {
		return cliErr("invalid_input", "a reason is required", false)
	}
	status := map[string]string{"resolve": "resolved", "block": "blocked", "unsupported": "unsupported", "fail": "failed", "requeue": "ready"}[target]
	now := s.now().Format(time.RFC3339Nano)
	var query string
	var args []any
	switch target {
	case "resolve":
		query = `UPDATE findings SET workflow_status='resolved', resolved_at=?, lease_owner=NULL, lease_expires_at=NULL, blocked_reason=NULL, required_next_action=NULL, updated_at=? WHERE finding_key=?`
		args = []any{now, now, key}
	case "requeue":
		query = `UPDATE findings SET workflow_status='ready', next_attempt_at=NULL, blocked_reason=NULL, required_next_action=NULL, lease_owner=NULL, lease_expires_at=NULL, updated_at=? WHERE finding_key=?`
		args = []any{now, key}
	default:
		query = `UPDATE findings SET workflow_status=?, blocked_reason=?, required_next_action=?, lease_owner=NULL, lease_expires_at=NULL, updated_at=? WHERE finding_key=?`
		args = []any{status, reason, next, now, key}
	}
	result, err := s.DB.DB.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	changed, _ := result.RowsAffected()
	if changed != 1 {
		return cliErr("not_found", "finding was not found", false)
	}
	eventName := map[string]string{"resolve": "resolved", "block": "blocked", "unsupported": "unsupported", "fail": "failed", "requeue": "requeued"}[target]
	return event(ctx, s.DB, key, eventName, reason)
}

func (s *Service) ExecuteOperation(ctx context.Context, input OperationInput) (map[string]any, error) {
	if strings.TrimSpace(input.FindingKey) == "" || strings.TrimSpace(input.StepID) == "" || strings.TrimSpace(input.OperationKind) == "" || strings.TrimSpace(input.Payload) == "" || strings.TrimSpace(input.Reasoning) == "" {
		return nil, cliErr("invalid_input", "finding_key, step_id, operation_kind, payload, and reasoning are required", false)
	}
	if err := validateOperationPayload(input.Payload); err != nil {
		return nil, cliErr("invalid_payload", err.Error(), false)
	}
	finding, err := s.ShowFinding(ctx, input.FindingKey)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(input.WorkerID) == "" || finding.LeaseOwner != input.WorkerID || finding.LeaseExpiresAt == nil || !finding.LeaseExpiresAt.After(s.now()) {
		return nil, s.leaseConflict(ctx, input.FindingKey, input.WorkerID, "inspect the finding and reclaim the lease before submitting an operation")
	}
	target := clientcli.Target{IP: finding.AssetIP}
	if target.IP == "" {
		target = clientcli.Target{Hostname: finding.AssetDNSName}
	}
	if target.IP == "" && target.Hostname == "" {
		return nil, cliErr("target_unavailable", "finding has no IP or DNS target", false)
	}
	requestHash := fmt.Sprintf("%x", sha256Bytes([]byte(strings.Join([]string{input.FindingKey, input.StepID, input.OperationKind, input.Payload, input.Reasoning}, "\x00"))))
	tx, err := s.DB.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var existingID, existingStatus string
	if err := tx.QueryRowContext(ctx, `SELECT operation_id, operation_status FROM finding_operations WHERE finding_key=? AND step_id=? AND request_hash=? ORDER BY submitted_at DESC LIMIT 1`, input.FindingKey, input.StepID, requestHash).Scan(&existingID, &existingStatus); err == nil {
		return map[string]any{"operation_id": existingID, "operation_status": existingStatus, "replayed": true}, nil
	}
	if err := tx.QueryRowContext(ctx, `SELECT operation_id, operation_status FROM finding_operations WHERE finding_key=? AND step_id=? AND operation_status IN ('prepared','submitting','submission_unknown','submitted','waiting_proxyma') ORDER BY COALESCE(submitted_at, '' ) DESC, operation_id DESC LIMIT 1`, input.FindingKey, input.StepID).Scan(&existingID, &existingStatus); err == nil {
		return nil, cliErrDetails("operation_pending", "an active operation already exists for this finding step", true, map[string]any{"operation_id": existingID, "operation_status": existingStatus, "recommended_next_action": "inspect or pulse the existing operation before creating another"})
	}
	if finding.WorkflowStatus != "in_progress" && finding.WorkflowStatus != "verification_pending" {
		return nil, cliErr("invalid_transition", "finding must be claimed before an operation", false)
	}
	var stepStatus string
	if err := tx.QueryRowContext(ctx, `SELECT status FROM remediation_steps WHERE step_id=? AND EXISTS (SELECT 1 FROM remediation_plans p WHERE p.plan_id=remediation_steps.plan_id AND p.finding_key=?)`, input.StepID, input.FindingKey).Scan(&stepStatus); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, cliErr("not_found", "step was not found for this finding", false)
		}
		return nil, err
	}
	if stepStatus == "completed" || stepStatus == "skipped" || stepStatus == "blocked" {
		return nil, cliErr("invalid_transition", "operation cannot be created for a completed, skipped, or blocked step", false)
	}
	operationID := uuid.NewString()
	now := s.now().Format(time.RFC3339Nano)
	if _, err := tx.ExecContext(ctx, `INSERT INTO finding_operations(operation_id, finding_key, step_id, operation_kind, request_hash, submitted_payload, operation_status, last_checked_at) VALUES (?, ?, ?, ?, ?, ?, 'prepared', ?)`, operationID, input.FindingKey, input.StepID, nullable(input.OperationKind), requestHash, input.Payload, now); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE remediation_steps SET status='running', operation_id=? WHERE step_id=?`, operationID, input.StepID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if s.Proxy == nil {
		return nil, cliErr("proxyma_unavailable", "Proxyma integration is not configured", true)
	}
	envelope, err := s.Proxy.Submit(ctx, clientcli.SubmitInput{UserGoal: input.Reasoning, Target: target, Payload: input.Payload, Reasoning: input.Reasoning, HarnessName: "proxyma-client-vm-workflow", Metadata: map[string]any{"proxyma_client_vm_workflow_operation_id": operationID, "finding_key": input.FindingKey, "step_id": input.StepID}})
	if err != nil {
		code, _ := proxymaError(err)
		status := "waiting_proxyma"
		_, _ = s.DB.DB.ExecContext(ctx, `UPDATE finding_operations SET operation_status=?, safe_result_summary=?, remote_error=?, diagnostic_classification=?, next_poll_at=?, poll_attempt_count=0, last_checked_at=? WHERE operation_id=?`, status, err.Error(), err.Error(), "proxyma_submission_error", s.now().Add(minPollInterval).Format(time.RFC3339Nano), s.now().Format(time.RFC3339Nano), operationID)
		if code == "not_found" {
			_ = s.FindingTransition(ctx, input.FindingKey, "block", "proxyma_access_unavailable", "provide or authorize Proxyma access", input.WorkerID)
		}
		return nil, err
	}
	if envelope.Task == nil || len(envelope.Task.Operations) == 0 {
		_, _ = s.DB.DB.ExecContext(ctx, `UPDATE finding_operations SET operation_status='waiting_proxyma', safe_result_summary=?, remote_error=?, diagnostic_classification='proxyma_submission_error', next_poll_at=?, poll_attempt_count=0, last_checked_at=? WHERE operation_id=?`, "proxyma_invalid_response: Proxyma client did not return durable task state", "Proxyma client did not return durable task state", s.now().Add(minPollInterval).Format(time.RFC3339Nano), s.now().Format(time.RFC3339Nano), operationID)
		return nil, cliErr("proxyma_invalid_response", "Proxyma client did not return durable task state", true)
	}
	operation := envelope.Task.Operations[len(envelope.Task.Operations)-1]
	_, err = s.DB.DB.ExecContext(ctx, `UPDATE finding_operations SET client_task_id=?, client_operation_id=?, client_task_revision=?, canonical_command=?, payload_kind=?, operation_status='waiting_proxyma', next_poll_at=?, poll_attempt_count=0, submitted_at=?, last_checked_at=? WHERE operation_id=?`, envelope.Task.ClientTaskID, operation.OperationID, envelope.Task.Revision, operation.CanonicalCommand, operation.PayloadKind, s.now().Add(minPollInterval).Format(time.RFC3339Nano), now, now, operationID)
	if err != nil {
		return nil, err
	}
	_, _ = s.DB.DB.ExecContext(ctx, `UPDATE findings SET workflow_status='waiting_proxyma', updated_at=? WHERE finding_key=?`, now, input.FindingKey)
	_ = event(ctx, s.DB, input.FindingKey, "operation_submitted", "Proxyma operation submitted")
	return map[string]any{"operation_id": operationID, "client_task_id": envelope.Task.ClientTaskID, "client_operation_id": operation.OperationID, "operation_status": "waiting_proxyma"}, nil
}

func sha256Bytes(value []byte) []byte { h := sha256.Sum256(value); return h[:] }

func leaseActive(value string, now time.Time) bool {
	if strings.TrimSpace(value) == "" {
		return false
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05"} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed.After(now)
		}
	}
	return false
}

func (s *Service) Pulse(ctx context.Context) (map[string]any, error) {
	result := map[string]any{"poll_deferred": false, "changed_operations": []map[string]any{}}
	if s.Proxy != nil {
		var nextPoll sql.NullString
		var due int
		now := s.now().Format(time.RFC3339Nano)
		if err := s.DB.DB.QueryRowContext(ctx, `SELECT COUNT(*), MIN(next_poll_at) FROM finding_operations WHERE operation_status IN ('prepared','submitting','submission_unknown','submitted','waiting_proxyma') AND (next_poll_at IS NULL OR next_poll_at <= ?)`, now).Scan(&due, &nextPoll); err != nil {
			return nil, err
		}
		if due == 0 {
			result["poll_deferred"] = true
			var scheduled sql.NullString
			if err := s.DB.DB.QueryRowContext(ctx, `SELECT MIN(next_poll_at) FROM finding_operations WHERE operation_status IN ('prepared','submitting','submission_unknown','submitted','waiting_proxyma') AND next_poll_at IS NOT NULL`, &scheduled).Scan(&scheduled); err == nil && scheduled.Valid {
				result["next_poll_at"] = scheduled.String
			}
		} else {
			envelope, err := s.Proxy.Resume(ctx)
			if err != nil {
				return nil, err
			}
			for _, task := range envelope.Tasks {
				changed := s.reconcileTask(ctx, task)
				result["changed_operations"] = append(result["changed_operations"].([]map[string]any), changed...)
			}
			var scheduled sql.NullString
			if err := s.DB.DB.QueryRowContext(ctx, `SELECT MIN(next_poll_at) FROM finding_operations WHERE operation_status IN ('prepared','submitting','submission_unknown','submitted','waiting_proxyma') AND next_poll_at IS NOT NULL`, &scheduled).Scan(&scheduled); err == nil && scheduled.Valid {
				result["next_poll_at"] = scheduled.String
			}
		}
	}
	status, err := s.Status(ctx)
	if err != nil {
		return nil, err
	}
	result["action_required"] = status.ActionRequired
	result["status"] = status
	return result, nil
}

const (
	minPollInterval = 5 * time.Second
	maxPollInterval = 60 * time.Second
)

func pollInterval(attempts int) time.Duration {
	interval := minPollInterval
	for i := 0; i < attempts; i++ {
		interval *= 2
		if interval >= maxPollInterval {
			return maxPollInterval
		}
	}
	return interval
}

func (s *Service) reconcileTask(ctx context.Context, task clientcli.TaskState) []map[string]any {
	var changed []map[string]any
	for _, operation := range task.Operations {
		var workflowID string
		if operation.Metadata != nil {
			if value, ok := operation.Metadata["proxyma_client_vm_workflow_operation_id"].(string); ok {
				workflowID = value
			}
		}
		if workflowID == "" {
			continue
		}
		var findingKey, stepID, operationKind string
		if err := s.DB.DB.QueryRowContext(ctx, `SELECT finding_key, COALESCE(step_id,''), operation_kind FROM finding_operations WHERE operation_id=?`, workflowID).Scan(&findingKey, &stepID, &operationKind); err != nil {
			continue
		}
		now := s.now().Format(time.RFC3339Nano)
		diagnostics := operationDiagnostics(operation, task, operationKind)
		status := "waiting_proxyma"
		terminal := false
		if diagnostics.Classification == "completed" {
			status, terminal = "completed", true
		} else if diagnostics.Classification == "remote_syntax_error" || diagnostics.Classification == "remote_command_error" || diagnostics.Classification == "target_access_error" {
			status, terminal = "failed", true
		}
		var oldStatus, oldClass string
		var attempts int
		_ = s.DB.DB.QueryRowContext(ctx, `SELECT operation_status, COALESCE(diagnostic_classification,''), COALESCE(poll_attempt_count,0) FROM finding_operations WHERE operation_id=?`, workflowID).Scan(&oldStatus, &oldClass, &attempts)
		nextPoll := s.now().Add(pollInterval(attempts + 1)).Format(time.RFC3339Nano)
		if terminal {
			nextPoll = ""
			attempts = 0
		} else {
			attempts++
		}
		_, _ = s.DB.DB.ExecContext(ctx, `UPDATE finding_operations SET operation_status=?, safe_result_summary=?, remote_stdout=?, result_usable=?, remote_exit_status=?, remote_stderr=?, remote_error=?, remote_result_truncated=?, diagnostic_classification=?, next_poll_at=NULLIF(?, ''), poll_attempt_count=?, completed_at=CASE WHEN ?='completed' THEN ? ELSE completed_at END, last_checked_at=? WHERE operation_id=?`, status, diagnostics.Summary, nullable(diagnostics.Stdout), boolInt(diagnostics.ResultUsable), nullableInt(diagnostics.ExitStatus), nullable(diagnostics.Stderr), nullable(diagnostics.Error), boolInt(diagnostics.Truncated), diagnostics.Classification, nextPoll, attempts, status, now, now, workflowID)
		if oldStatus != status || oldClass != diagnostics.Classification {
			changed = append(changed, map[string]any{"finding_key": findingKey, "step_id": stepID, "operation_kind": operationKind, "operation_id": workflowID, "operation_status": status, "result_usable": diagnostics.ResultUsable, "remote_stdout": diagnostics.Stdout, "diagnostic_classification": diagnostics.Classification, "remote_exit_status": diagnostics.ExitStatus, "remote_stderr": diagnostics.Stderr, "remote_error": diagnostics.Error, "safe_result_summary": diagnostics.Summary, "recommended_next_action": diagnostics.RecommendedNextAction})
		}
		if status == "completed" {
			_, _ = s.DB.DB.ExecContext(ctx, `UPDATE findings SET workflow_status='verification_pending', updated_at=? WHERE finding_key=?`, now, findingKey)
			_ = event(ctx, s.DB, findingKey, "operation_completed", "Proxyma operation completed; verification required")
		}
		if status == "failed" {
			_, _ = s.DB.DB.ExecContext(ctx, `UPDATE findings SET workflow_status='failed', blocked_reason=?, required_next_action=?, lease_owner=NULL, lease_expires_at=NULL, updated_at=? WHERE finding_key=?`, diagnostics.Classification, diagnostics.RecommendedNextAction, now, findingKey)
			_ = event(ctx, s.DB, findingKey, "operation_failed", "Proxyma operation failed")
		}
	}
	return changed
}
