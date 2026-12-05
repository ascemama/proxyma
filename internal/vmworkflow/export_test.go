package vmworkflow

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"
)

func TestRunExportCreatesWorkbookCSVAndReadOnlySnapshot(t *testing.T) {
	db := testDatabase(t)
	importVulnerabilityFixture(t, db)

	outDir := t.TempDir()
	workbook := filepath.Join(outDir, "review.xlsx")
	result, err := RunExport(context.Background(), db.Path, ExportOptions{Output: workbook, SinceDays: -1})
	if err != nil {
		t.Fatal(err)
	}
	if result.FindingRows != 3 || result.SheetRows["Findings"] != 3 || result.SheetRows["Raw Findings"] != 3 {
		t.Fatalf("unexpected export result: %#v", result)
	}
	if _, err := os.Stat(result.WorkbookPath); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(result.CSVPath); err != nil {
		t.Fatal(err)
	}

	file, err := excelize.OpenFile(result.WorkbookPath)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	wantSheets := []string{"Findings", "Plans and Steps", "Operations", "Events", "Observations", "Asset Access", "Reports", "Raw Findings", "Data Quality", "Export Info", "Harness Context", "Harness Field Mapping"}
	if got := file.GetSheetList(); strings.Join(got, "\x00") != strings.Join(wantSheets, "\x00") {
		t.Fatalf("sheets=%v, want %v", got, wantSheets)
	}
	rows, err := file.GetRows("Findings")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 4 || rows[0][0] != "finding_key" || rows[0][20] != "workflow_status" {
		t.Fatalf("unexpected Findings rows: %#v", rows)
	}
	if rows[1][20] != "ready" {
		t.Fatalf("unexpected first finding status: %#v", rows[1])
	}
	rawRows, err := file.GetRows("Raw Findings")
	if err != nil {
		t.Fatal(err)
	}
	if len(rawRows) != 4 || rawRows[0][0] != "finding_key" || !strings.HasPrefix(rawRows[1][1], "{") {
		t.Fatalf("raw finding data was not preserved: %#v", rawRows)
	}
	contextRows, err := file.GetRows("Harness Context")
	if err != nil {
		t.Fatal(err)
	}
	if len(contextRows) != 4 || contextRows[0][0] != "finding_key" || contextRows[0][9] != "inspect_payload_json" {
		t.Fatalf("unexpected Harness Context rows: %#v", contextRows)
	}
	if !strings.Contains(contextRows[1][9], `"evidence"`) || !strings.Contains(contextRows[1][9], `"remediation"`) || contextRows[1][15] == "" || contextRows[1][16] == "" {
		t.Fatalf("Harness Context did not preserve API finding context: %#v", contextRows[1])
	}
	operationRows, err := file.GetRows("Operations")
	if err != nil {
		t.Fatal(err)
	}
	if len(operationRows) == 0 || operationRows[0][10] != "submitted_payload" || operationRows[0][17] != "diagnostic_classification" || operationRows[0][24] != "remote_stdout" || operationRows[0][25] != "result_usable" {
		t.Fatalf("Operations sheet did not expose payload diagnostics: %#v", operationRows)
	}
	mappingRows, err := file.GetRows("Harness Field Mapping")
	if err != nil {
		t.Fatal(err)
	}
	if len(mappingRows) < 4 || mappingRows[0][0] != "source_field" {
		t.Fatalf("unexpected Harness Field Mapping rows: %#v", mappingRows)
	}

	csvFile, err := os.Open(result.CSVPath)
	if err != nil {
		t.Fatal(err)
	}
	defer csvFile.Close()
	csvRows, err := csv.NewReader(csvFile).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(csvRows) != 4 || len(csvRows[0]) != len(rows[0]) {
		t.Fatalf("CSV rows=%d columns=%d, workbook rows=%d columns=%d", len(csvRows), len(csvRows[0]), len(rows), len(rows[0]))
	}

	before, err := os.Stat(db.Path)
	if err != nil {
		t.Fatal(err)
	}
	ro, err := OpenReadOnlyDatabase(db.Path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ro.DB.Exec(`CREATE TABLE export_must_not_write (value TEXT)`); err == nil {
		t.Fatal("read-only database accepted a write")
	}
	if err := ro.Close(); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(db.Path)
	if err != nil {
		t.Fatal(err)
	}
	if !before.ModTime().Equal(after.ModTime()) || before.Size() != after.Size() {
		t.Fatalf("read-only access changed database metadata: before=%v/%d after=%v/%d", before.ModTime(), before.Size(), after.ModTime(), after.Size())
	}
}

func TestRunExportAppliesStateAndSinceFiltersToRelatedSheets(t *testing.T) {
	db := testDatabase(t)
	importVulnerabilityFixture(t, db)
	var keys []string
	rows, err := db.DB.Query(`SELECT finding_key FROM findings ORDER BY finding_key`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			t.Fatal(err)
		}
		keys = append(keys, key)
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	if len(keys) != 3 {
		t.Fatalf("fixture keys=%d", len(keys))
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	old := time.Now().UTC().Add(-45 * 24 * time.Hour).Format(time.RFC3339Nano)
	if _, err := db.DB.Exec(`UPDATE findings SET workflow_status='blocked', updated_at=? WHERE finding_key=?`, now, keys[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`UPDATE findings SET workflow_status='failed', updated_at=? WHERE finding_key=?`, now, keys[1]); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`UPDATE findings SET workflow_status='ready', updated_at=? WHERE finding_key=?`, old, keys[2]); err != nil {
		t.Fatal(err)
	}

	result, err := RunExport(context.Background(), db.Path, ExportOptions{Output: filepath.Join(t.TempDir(), "filtered.xlsx"), States: "failed,blocked,failed", SinceDays: 30})
	if err != nil {
		t.Fatal(err)
	}
	if result.FindingRows != 2 || result.SheetRows["Events"] != 2 || result.SheetRows["Observations"] != 2 || result.SheetRows["Reports"] != 1 || result.SheetRows["Harness Context"] != 2 {
		t.Fatalf("unexpected filtered result: %#v", result)
	}
	if strings.Join(result.States, ",") != "blocked,failed" {
		t.Fatalf("normalized states=%v", result.States)
	}
}

func TestHarnessContextDiagnostics(t *testing.T) {
	finding := Finding{FindingKey: "finding:test", Evidence: "path=/etc/example", Remediation: "set mode 0644"}
	payload, err := json.Marshal(finding)
	if err != nil {
		t.Fatal(err)
	}
	context := diagnoseHarnessPayload(finding, payload, finding.Evidence, finding.Remediation, "available", "", "")
	if context.Classification != "api_payload_complete" || len(context.MissingAPIFields) != 0 {
		t.Fatalf("complete payload diagnostic=%#v", context)
	}

	missingPayload := []byte(`{"finding_key":"finding:test"}`)
	context = diagnoseHarnessPayload(finding, missingPayload, finding.Evidence, finding.Remediation, "available", "", "")
	if context.Classification != "stored_but_not_exposed" || strings.Join(context.MissingAPIFields, ",") != "evidence,remediation" {
		t.Fatalf("missing payload diagnostic=%#v", context)
	}

	context = diagnoseHarnessPayload(finding, payload, finding.Evidence, finding.Remediation, "available", "completed", "")
	if context.Classification != "operation_completed_without_result" {
		t.Fatalf("empty operation result diagnostic=%#v", context)
	}

	context = diagnoseHarnessPayload(Finding{}, []byte(`{"finding_key":"finding:test"}`), "", "", "not_found", "", "")
	if context.Classification != "access_not_reconciled" {
		t.Fatalf("access diagnostic=%#v", context)
	}
}

func TestExportValidation(t *testing.T) {
	if _, err := parseExportStates("ready,unknown"); err == nil {
		t.Fatal("expected invalid state error")
	}
	if _, err := parseExportStates("ready,"); err == nil {
		t.Fatal("expected empty state error")
	}
	if _, _, err := validateExportPaths("/tmp/workflow.sqlite", ExportOptions{Output: "/tmp/review.csv"}); err == nil {
		t.Fatal("expected xlsx extension error")
	}
	if _, _, err := validateExportPaths("/tmp/workflow.sqlite", ExportOptions{Output: "/tmp/workflow.sqlite"}); err == nil {
		t.Fatal("expected database overwrite error")
	}
	if _, _, _, err := prepareExport("/tmp/workflow.sqlite", ExportOptions{SinceDays: -2}); err == nil {
		t.Fatal("expected negative since-days error")
	}
}

func TestOpenReadOnlyDatabaseDoesNotCreateMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing.sqlite")
	if _, err := OpenReadOnlyDatabase(path); err == nil {
		t.Fatal("expected missing database error")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("missing database was created: %v", err)
	}
}

func importVulnerabilityFixture(t *testing.T, db *Database) {
	t.Helper()
	profile := filepath.Join("..", "..", "harness", "workflows", "vulnerability-management", "profiles", "nessus-detailed.json")
	fixture := filepath.Join("..", "..", "harness", "workflows", "vulnerability-management", "tests", "fixtures", "nessus-detailed-sample.csv")
	if _, err := ImportReport(context.Background(), db, profile, fixture); err != nil {
		t.Fatal(err)
	}
}
