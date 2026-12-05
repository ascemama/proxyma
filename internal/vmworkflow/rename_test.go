package vmworkflow

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"proxyma/internal/clientcli"

	_ "modernc.org/sqlite"
)

func TestFreshDatabaseUsesCurrentSchemaVersion(t *testing.T) {
	db, err := OpenDatabase(filepath.Join(t.TempDir(), "workflow.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	var version int
	if err := db.DB.QueryRow(`SELECT MAX(version) FROM schema_migrations`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != 5 {
		t.Fatalf("schema version = %d, want 5", version)
	}
}

func TestOpenDatabaseRejectsPreviousSchemaVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "workflow.sqlite")
	db, err := OpenDatabase(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`DELETE FROM schema_migrations`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`INSERT INTO schema_migrations(version, description, applied_at) VALUES (1, 'old schema', ?)`, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	_, err = OpenDatabase(path)
	if err == nil || !strings.Contains(err.Error(), "recreate the workflow database") {
		t.Fatalf("OpenDatabase error = %v, want explicit old-schema rejection", err)
	}
}

func TestOpenDatabaseUpgradesSchemaVersionTwoAdditively(t *testing.T) {
	path := filepath.Join(t.TempDir(), "workflow.sqlite")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, description TEXT NOT NULL, applied_at TEXT NOT NULL)`); err != nil {
		raw.Close()
		t.Fatal(err)
	}
	contents, err := migrationFS.ReadFile("migrations/001_vulnerability_management.sql")
	if err != nil {
		raw.Close()
		t.Fatal(err)
	}
	if _, err := raw.Exec(string(contents)); err != nil {
		raw.Close()
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO schema_migrations(version, description, applied_at) VALUES (2, 'initial', ?)`, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		raw.Close()
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := OpenDatabase(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var version int
	if err := db.DB.QueryRow(`SELECT MAX(version) FROM schema_migrations`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != 5 {
		t.Fatalf("schema version=%d, want 5", version)
	}
	var columnCount int
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('finding_operations') WHERE name='submitted_payload'`).Scan(&columnCount); err != nil {
		t.Fatal(err)
	}
	if columnCount != 1 {
		t.Fatal("schema v2 database was not upgraded with operation diagnostics")
	}
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('finding_operations') WHERE name='next_poll_at'`).Scan(&columnCount); err != nil {
		t.Fatal(err)
	}
	if columnCount != 1 {
		t.Fatal("schema v2 database was not upgraded with polling state")
	}
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('finding_operations') WHERE name IN ('remote_stdout', 'result_usable')`).Scan(&columnCount); err != nil {
		t.Fatal(err)
	}
	if columnCount != 2 {
		t.Fatal("schema v2 database was not upgraded with bounded operation result output")
	}
}

func TestOpenDatabaseDoesNotCreateParentForMissingOldDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing", "workflow.sqlite")
	_, err := OpenReadOnlyDatabase(path)
	if err == nil {
		t.Fatal("expected missing database error")
	}
	if _, statErr := os.Stat(filepath.Dir(path)); !os.IsNotExist(statErr) {
		t.Fatalf("read-only open created database parent: stat error = %v", statErr)
	}
}

func TestRunUsesRenamedDatabaseEnvironmentVariable(t *testing.T) {
	newPath := filepath.Join(t.TempDir(), "workflow.sqlite")
	oldPath := filepath.Join(t.TempDir(), "old-workflow.sqlite")
	t.Setenv("PROXYMA_CLIENT_VM_WORKFLOW_DB", newPath)
	t.Setenv("VM_WORKFLOW_DB", oldPath)

	var output bytes.Buffer
	if code := Run([]string{"status"}, &output, &output); code != 0 {
		t.Fatalf("Run exit code = %d, output = %s", code, output.String())
	}
	if _, err := os.Stat(newPath); err != nil {
		t.Fatalf("new environment variable did not select database: %v", err)
	}
	if _, err := os.Stat(oldPath); !os.IsNotExist(err) {
		t.Fatalf("legacy environment variable was used: stat error = %v", err)
	}
}

func TestOperationUsesRenamedPersistedIdentifiers(t *testing.T) {
	db := testDatabase(t)
	profile := filepath.Join("..", "..", "harness", "workflows", "vulnerability-management", "profiles", "nessus-detailed.json")
	fixture := filepath.Join("..", "..", "harness", "workflows", "vulnerability-management", "tests", "fixtures", "nessus-detailed-sample.csv")
	if _, err := ImportReport(context.Background(), db, profile, fixture); err != nil {
		t.Fatal(err)
	}
	service := NewService(db, nil)
	finding, err := service.Claim(context.Background(), "rename-test-worker", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.PlanCreate(context.Background(), PlanInput{
		FindingKey: finding.FindingKey,
		Goal:       "test renamed identifiers",
		Steps:      []StepInput{{Kind: "remediate", Description: "test step"}},
		WorkerID:   "rename-test-worker",
	}, false); err != nil {
		t.Fatal(err)
	}
	var stepID string
	if err := db.DB.QueryRow(`SELECT s.step_id FROM remediation_steps s JOIN remediation_plans p ON p.plan_id=s.plan_id WHERE p.finding_key=?`, finding.FindingKey).Scan(&stepID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Step(context.Background(), "start", stepID, "", "", "rename-test-worker"); err != nil {
		t.Fatal(err)
	}

	proxy := &renameRecordingProxyma{}
	service = NewService(db, proxy)
	if _, err := service.ExecuteOperation(context.Background(), OperationInput{
		FindingKey:    finding.FindingKey,
		StepID:        stepID,
		OperationKind: "remediate",
		Payload:       "echo test",
		Reasoning:     "test renamed identifiers",
		WorkerID:      "rename-test-worker",
	}); err != nil {
		t.Fatal(err)
	}
	if proxy.input.HarnessName != "proxyma-client-vm-workflow" {
		t.Fatalf("harness name = %q", proxy.input.HarnessName)
	}
	if _, ok := proxy.input.Metadata["proxyma_client_vm_workflow_operation_id"]; !ok {
		t.Fatalf("renamed operation metadata missing: %#v", proxy.input.Metadata)
	}
	if _, ok := proxy.input.Metadata["vm_workflow_operation_id"]; ok {
		t.Fatalf("legacy operation metadata unexpectedly present: %#v", proxy.input.Metadata)
	}
}

type renameRecordingProxyma struct {
	input clientcli.SubmitInput
}

func (p *renameRecordingProxyma) Resolve(context.Context, clientcli.Target) (clientcli.Envelope, error) {
	return clientcli.Envelope{OK: true}, nil
}

func (p *renameRecordingProxyma) Submit(_ context.Context, input clientcli.SubmitInput) (clientcli.Envelope, error) {
	p.input = input
	return clientcli.Envelope{Task: &clientcli.TaskState{
		ClientTaskID: "rename-test-task",
		Revision:     1,
		Operations:   []clientcli.Operation{{OperationID: "rename-test-operation", Phase: "prepared"}},
	}}, nil
}

func (p *renameRecordingProxyma) Resume(context.Context) (clientcli.Envelope, error) {
	return clientcli.Envelope{OK: true}, nil
}
