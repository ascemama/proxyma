package vmworkflow

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"proxyma/internal/clientcli"
)

func importAndClaim(t *testing.T, worker string) (*Database, *Service, Finding) {
	t.Helper()
	db := testDatabase(t)
	profile := filepath.Join("..", "..", "harness", "workflows", "vulnerability-management", "profiles", "nessus-detailed.json")
	fixture := filepath.Join("..", "..", "harness", "workflows", "vulnerability-management", "tests", "fixtures", "nessus-detailed-sample.csv")
	if _, err := ImportReport(context.Background(), db, profile, fixture); err != nil {
		t.Fatal(err)
	}
	service := NewService(db, nil)
	finding, err := service.Claim(context.Background(), worker, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	return db, service, finding
}

func TestLeaseRenewalCoversRetryableStatesAndRejectsTerminalStates(t *testing.T) {
	db, service, finding := importAndClaim(t, "lease-worker")
	now := time.Now().UTC()
	for _, state := range []string{"in_progress", "waiting_proxyma", "verification_pending"} {
		if _, err := db.DB.Exec(`UPDATE findings SET workflow_status=?, lease_owner=?, lease_expires_at=? WHERE finding_key=?`, state, "lease-worker", now.Add(time.Minute).Format(time.RFC3339Nano), finding.FindingKey); err != nil {
			t.Fatal(err)
		}
		if err := service.RenewLease(context.Background(), finding.FindingKey, "lease-worker", time.Minute); err != nil {
			t.Fatalf("renew %s: %v", state, err)
		}
	}
	if _, err := db.DB.Exec(`UPDATE findings SET workflow_status='failed', lease_owner=?, lease_expires_at=? WHERE finding_key=?`, "lease-worker", now.Add(time.Minute).Format(time.RFC3339Nano), finding.FindingKey); err != nil {
		t.Fatal(err)
	}
	err := service.RenewLease(context.Background(), finding.FindingKey, "lease-worker", time.Minute)
	var typed *workflowError
	if !errors.As(err, &typed) || typed.Code != "lease_conflict" {
		t.Fatalf("renew terminal error=%v", err)
	}
	details, ok := typed.Details.(map[string]any)
	if !ok || details["workflow_status"] != "failed" || details["lease_expired"] != false || details["owned_by_worker"] != true {
		t.Fatalf("lease conflict details=%#v", typed.Details)
	}
}

func TestExpiredInProgressLeaseCanBeReclaimedButActiveLeaseCannot(t *testing.T) {
	db, service, finding := importAndClaim(t, "old-worker")
	if _, err := db.DB.Exec(`UPDATE findings SET workflow_status='resolved', lease_owner=NULL, lease_expires_at=NULL WHERE finding_key<>?`, finding.FindingKey); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`UPDATE findings SET workflow_status='in_progress', lease_owner='old-worker', lease_expires_at=? WHERE finding_key=?`, time.Now().UTC().Add(-time.Minute).Format(time.RFC3339Nano), finding.FindingKey); err != nil {
		t.Fatal(err)
	}
	claimed, err := service.Claim(context.Background(), "new-worker", time.Minute)
	if err != nil || claimed.LeaseOwner != "new-worker" {
		t.Fatalf("expired reclaim finding=%#v err=%v", claimed, err)
	}
	if _, err := db.DB.Exec(`UPDATE findings SET workflow_status='in_progress', lease_owner='new-worker', lease_expires_at=? WHERE finding_key=?`, time.Now().UTC().Add(time.Minute).Format(time.RFC3339Nano), finding.FindingKey); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Claim(context.Background(), "other-worker", time.Minute); err == nil {
		t.Fatal("active lease was reclaimed")
	}
}

func TestTargetedClaimReclaimsOnlyRequestedFinding(t *testing.T) {
	db, service, finding := importAndClaim(t, "targeted-old-worker")
	if _, err := db.DB.Exec(`UPDATE findings SET workflow_status='in_progress', lease_owner='targeted-old-worker', lease_expires_at=? WHERE finding_key=?`, time.Now().UTC().Add(-time.Minute).Format(time.RFC3339Nano), finding.FindingKey); err != nil {
		t.Fatal(err)
	}
	claimed, err := service.ClaimFinding(context.Background(), finding.FindingKey, "targeted-new-worker", time.Minute)
	if err != nil || claimed.FindingKey != finding.FindingKey || claimed.LeaseOwner != "targeted-new-worker" {
		t.Fatalf("targeted claim=%#v err=%v", claimed, err)
	}
	if _, err := db.DB.Exec(`UPDATE findings SET lease_expires_at=? WHERE finding_key=?`, time.Now().UTC().Add(time.Minute).Format(time.RFC3339Nano), finding.FindingKey); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ClaimFinding(context.Background(), finding.FindingKey, "other-worker", time.Minute); err == nil {
		t.Fatal("targeted claim bypassed active lease")
	}
}

func TestInspectPlanReturnsCompletedAndBlockedPlans(t *testing.T) {
	db, service, finding := importAndClaim(t, "plan-inspect-worker")
	if _, err := service.PlanCreate(context.Background(), PlanInput{FindingKey: finding.FindingKey, Goal: "inspect plan history", Steps: []StepInput{{Kind: "assessment", Description: "inspect"}}, WorkerID: "plan-inspect-worker"}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`UPDATE remediation_plans SET status='completed' WHERE finding_key=?`, finding.FindingKey); err != nil {
		t.Fatal(err)
	}
	plan, err := service.InspectPlan(context.Background(), finding.FindingKey)
	if err != nil || plan["status"] != "completed" {
		t.Fatalf("completed plan=%#v err=%v", plan, err)
	}
	if _, err := db.DB.Exec(`UPDATE remediation_plans SET status='blocked' WHERE finding_key=?`, finding.FindingKey); err != nil {
		t.Fatal(err)
	}
	plan, err = service.InspectPlan(context.Background(), finding.FindingKey)
	if err != nil || plan["status"] != "blocked" {
		t.Fatalf("blocked plan=%#v err=%v", plan, err)
	}
}

func TestRequeueRejectsFindingWithPendingOperation(t *testing.T) {
	db, service, finding := importAndClaim(t, "requeue-worker")
	if _, err := db.DB.Exec(`INSERT INTO finding_operations(operation_id, finding_key, operation_kind, operation_status, submitted_at) VALUES ('pending-requeue-op', ?, 'verification', 'waiting_proxyma', ?)`, finding.FindingKey, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	err := service.FindingTransition(context.Background(), finding.FindingKey, "requeue", "pending infrastructure recovery", "pulse existing operation", "requeue-worker")
	var typed *workflowError
	if !errors.As(err, &typed) || typed.Code != "operation_pending" || !typed.Retryable {
		t.Fatalf("requeue error=%v", err)
	}
	var status string
	if err := db.DB.QueryRow(`SELECT workflow_status FROM findings WHERE finding_key=?`, finding.FindingKey).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "in_progress" {
		t.Fatalf("requeue mutated finding to %s", status)
	}
	if _, err := db.DB.Exec(`UPDATE findings SET workflow_status='ready', lease_owner=NULL, lease_expires_at=NULL WHERE finding_key=?`, finding.FindingKey); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`UPDATE findings SET workflow_status='resolved', lease_owner=NULL, lease_expires_at=NULL WHERE finding_key<>?`, finding.FindingKey); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Claim(context.Background(), "global-worker", time.Minute); err == nil {
		t.Fatal("global claim ignored ready finding with pending operation")
	} else if !errors.As(err, &typed) || typed.Code != "operation_pending" {
		t.Fatalf("global claim error=%v", err)
	}
}

func TestOperationReplayAndActiveDuplicateGuard(t *testing.T) {
	db, service, finding := importAndClaim(t, "operation-worker")
	if _, err := service.PlanCreate(context.Background(), PlanInput{FindingKey: finding.FindingKey, Goal: "test operation guard", Steps: []StepInput{{Kind: "assessment", Description: "inspect"}}, WorkerID: "operation-worker"}, false); err != nil {
		t.Fatal(err)
	}
	var stepID string
	if err := db.DB.QueryRow(`SELECT current_step_id FROM findings WHERE finding_key=?`, finding.FindingKey).Scan(&stepID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Step(context.Background(), "start", stepID, "", "", "operation-worker"); err != nil {
		t.Fatal(err)
	}
	proxy := &renameRecordingProxyma{}
	service.Proxy = proxy
	input := OperationInput{FindingKey: finding.FindingKey, StepID: stepID, OperationKind: "assessment", Payload: "echo first", Reasoning: "first", WorkerID: "operation-worker"}
	first, err := service.ExecuteOperation(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := service.ExecuteOperation(context.Background(), input)
	if err != nil || replay["replayed"] != true {
		t.Fatalf("replay=%#v err=%v", replay, err)
	}
	input.Payload = "echo corrected"
	_, err = service.ExecuteOperation(context.Background(), input)
	var typed *workflowError
	if !errors.As(err, &typed) || typed.Code != "operation_pending" {
		t.Fatalf("duplicate error=%v", err)
	}
	details, ok := typed.Details.(map[string]any)
	if !ok || details["operation_id"] != first["operation_id"] || details["operation_status"] != "waiting_proxyma" {
		t.Fatalf("duplicate details=%#v", typed.Details)
	}
}

func TestStepCompletionRequiresUsableOperationButAllowsManualStep(t *testing.T) {
	db, service, finding := importAndClaim(t, "step-worker")
	if _, err := service.PlanCreate(context.Background(), PlanInput{FindingKey: finding.FindingKey, Goal: "test step guard", Steps: []StepInput{{Kind: "assessment", Description: "inspect"}, {Kind: "manual", Description: "manual"}}, WorkerID: "step-worker"}, false); err != nil {
		t.Fatal(err)
	}
	var stepID, manualID string
	if err := db.DB.QueryRow(`SELECT step_id FROM remediation_steps WHERE ordinal=1`).Scan(&stepID); err != nil {
		t.Fatal(err)
	}
	if err := db.DB.QueryRow(`SELECT step_id FROM remediation_steps WHERE ordinal=2`).Scan(&manualID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Step(context.Background(), "start", stepID, "", "", "step-worker"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`INSERT INTO finding_operations(operation_id, finding_key, step_id, operation_kind, operation_status, safe_result_summary, diagnostic_classification) VALUES ('incomplete-op', ?, ?, 'assessment', 'waiting_proxyma', '', 'missing_operation_result')`, finding.FindingKey, stepID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`UPDATE remediation_steps SET operation_id='incomplete-op' WHERE step_id=?`, stepID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Step(context.Background(), "complete", stepID, "done", "evidence", "step-worker"); err == nil {
		t.Fatal("completed a step with an unusable operation")
	} else {
		var typed *workflowError
		if !errors.As(err, &typed) || typed.Code != "step_operation_incomplete" {
			t.Fatalf("step error=%v", err)
		}
	}
	if _, err := service.Step(context.Background(), "block", stepID, "operation output is not available", "", "step-worker"); err == nil {
		t.Fatal("blocked a step with a pending operation")
	} else {
		var typed *workflowError
		if !errors.As(err, &typed) || typed.Code != "step_block_pending_operation" || !typed.Retryable {
			t.Fatalf("step block error=%v", err)
		}
	}
	if _, err := service.Step(context.Background(), "start", manualID, "", "", "step-worker"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Step(context.Background(), "complete", manualID, "manual complete", "manual evidence", "step-worker"); err != nil {
		t.Fatalf("manual step completion: %v", err)
	}
}

func TestStepBlockCascadesAndReportsLeaseRelease(t *testing.T) {
	db, service, finding := importAndClaim(t, "block-worker")
	if _, err := service.PlanCreate(context.Background(), PlanInput{FindingKey: finding.FindingKey, Goal: "block test", Steps: []StepInput{{Kind: "assessment", Description: "inspect"}}, WorkerID: "block-worker"}, false); err != nil {
		t.Fatal(err)
	}
	var stepID string
	if err := db.DB.QueryRow(`SELECT current_step_id FROM findings WHERE finding_key=?`, finding.FindingKey).Scan(&stepID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Step(context.Background(), "start", stepID, "", "", "block-worker"); err != nil {
		t.Fatal(err)
	}
	result, err := service.Step(context.Background(), "block", stepID, "target is not supported", "", "block-worker")
	if err != nil || result.Status != "blocked" || result.FindingStatus != "blocked" || result.PlanStatus != "blocked" || !result.LeaseReleased {
		t.Fatalf("step block result=%#v err=%v", result, err)
	}
	if err := service.FindingTransition(context.Background(), finding.FindingKey, "block", "duplicate", "", "block-worker"); err == nil {
		t.Fatal("duplicate finding block succeeded")
	} else {
		var typed *workflowError
		if !errors.As(err, &typed) || typed.Code != "finding_already_blocked" {
			t.Fatalf("duplicate finding block error=%v", err)
		}
	}
	if err := service.ReleaseLease(context.Background(), finding.FindingKey, "block-worker"); err == nil {
		t.Fatal("duplicate lease release succeeded")
	} else {
		var typed *workflowError
		if !errors.As(err, &typed) || typed.Code != "lease_already_released" {
			t.Fatalf("duplicate lease release error=%v", err)
		}
	}
}

type pulseRecordingProxyma struct {
	calls int
	env   clientcli.Envelope
}

func (p *pulseRecordingProxyma) Resolve(context.Context, clientcli.Target) (clientcli.Envelope, error) {
	return clientcli.Envelope{OK: true}, nil
}

func (p *pulseRecordingProxyma) Submit(context.Context, clientcli.SubmitInput) (clientcli.Envelope, error) {
	return clientcli.Envelope{}, nil
}

func (p *pulseRecordingProxyma) Resume(context.Context) (clientcli.Envelope, error) {
	p.calls++
	return p.env, nil
}

func TestPulseDefersUntilDueAndReturnsChangedDiagnostics(t *testing.T) {
	db, service, finding := importAndClaim(t, "pulse-worker")
	base := time.Now().UTC().Truncate(time.Second)
	service.Now = func() time.Time { return base }
	if _, err := db.DB.Exec(`INSERT INTO finding_operations(operation_id, finding_key, operation_kind, operation_status, next_poll_at, poll_attempt_count) VALUES ('pulse-op', ?, 'assessment', 'waiting_proxyma', ?, 0)`, finding.FindingKey, base.Add(10*time.Second).Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	exit := 0
	proxy := &pulseRecordingProxyma{env: clientcli.Envelope{Tasks: []clientcli.TaskState{{Status: "pending", Operations: []clientcli.Operation{{OperationID: "remote-op", Phase: "completed", Result: &clientcli.Result{Stdout: "uid=0 gid=0\n", ExitStatus: &exit}, Metadata: map[string]any{"proxyma_client_vm_workflow_operation_id": "pulse-op"}}}}}}}
	service.Proxy = proxy
	deferred, err := service.Pulse(context.Background())
	if err != nil || deferred["poll_deferred"] != true || proxy.calls != 0 {
		t.Fatalf("deferred=%#v calls=%d err=%v", deferred, proxy.calls, err)
	}
	if _, err := db.DB.Exec(`UPDATE finding_operations SET next_poll_at=? WHERE operation_id='pulse-op'`, base.Add(-time.Second).Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	polled, err := service.Pulse(context.Background())
	if err != nil || proxy.calls != 1 {
		t.Fatalf("polled=%#v calls=%d err=%v", polled, proxy.calls, err)
	}
	changed, ok := polled["changed_operations"].([]map[string]any)
	if !ok || len(changed) != 1 || changed[0]["operation_id"] != "pulse-op" || changed[0]["operation_status"] != "completed" || changed[0]["finding_key"] != finding.FindingKey || changed[0]["operation_kind"] != "assessment" || changed[0]["result_usable"] != true || changed[0]["remote_stdout"] != "uid=0 gid=0" {
		t.Fatalf("changed=%#v", polled["changed_operations"])
	}
}
