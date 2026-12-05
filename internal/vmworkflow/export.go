package vmworkflow

import (
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/xuri/excelize/v2"
)

const maxExcelRows = 1048576

// ExportOptions controls a read-only workflow export.
type ExportOptions struct {
	Output    string
	CSVOutput string
	States    string
	SinceDays int
	Force     bool
}

// ExportResult is returned by the export command as its JSON envelope data.
type ExportResult struct {
	WorkbookPath string         `json:"workbook_path"`
	CSVPath      string         `json:"csv_path"`
	FindingRows  int            `json:"finding_rows"`
	SheetRows    map[string]int `json:"sheet_rows"`
	States       []string       `json:"states,omitempty"`
	SinceDays    *int           `json:"since_days,omitempty"`
}

type exportSheet struct {
	Name    string
	Headers []string
	Rows    [][]string
}

type exportSnapshot struct {
	Sheets        []exportSheet
	Findings      exportSheet
	ExportInfo    exportSheet
	GeneratedAt   time.Time
	SchemaVersion int
}

type exportFilter struct {
	Where string
	Args  []any
}

func RunExport(ctx context.Context, dbPath string, options ExportOptions) (ExportResult, error) {
	filter, states, sinceDays, err := prepareExport(dbPath, options)
	if err != nil {
		return ExportResult{}, err
	}
	workbookPath, csvPath, err := validateExportPaths(dbPath, options)
	if err != nil {
		return ExportResult{}, err
	}
	options.Output = workbookPath
	options.CSVOutput = csvPath

	db, err := OpenReadOnlyDatabase(dbPath)
	if err != nil {
		return ExportResult{}, err
	}
	defer db.Close()

	tx, err := db.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return ExportResult{}, fmt.Errorf("begin export snapshot: %w", err)
	}
	snapshot, err := buildExportSnapshot(ctx, tx, filter, states, sinceDays, db.Path, options)
	if err != nil {
		_ = tx.Rollback()
		return ExportResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return ExportResult{}, fmt.Errorf("commit export snapshot: %w", err)
	}

	if err := writeExportFiles(snapshot, workbookPath, csvPath, options.Force); err != nil {
		return ExportResult{}, err
	}
	result := ExportResult{
		WorkbookPath: workbookPath,
		CSVPath:      csvPath,
		FindingRows:  len(snapshot.Findings.Rows),
		SheetRows:    make(map[string]int, len(snapshot.Sheets)),
		States:       states,
	}
	if sinceDays >= 0 {
		result.SinceDays = &sinceDays
	}
	for _, sheet := range snapshot.Sheets {
		result.SheetRows[sheet.Name] = len(sheet.Rows)
	}
	return result, nil
}

func prepareExport(dbPath string, options ExportOptions) (exportFilter, []string, int, error) {
	if strings.TrimSpace(dbPath) == "" {
		return exportFilter{}, nil, 0, fmt.Errorf("database path is required")
	}
	if options.SinceDays < -1 {
		return exportFilter{}, nil, 0, fmt.Errorf("since-days cannot be negative")
	}
	states, err := parseExportStates(options.States)
	if err != nil {
		return exportFilter{}, nil, 0, err
	}
	where := []string{"1=1"}
	args := []any{}
	if len(states) > 0 {
		placeholders := make([]string, len(states))
		for i, state := range states {
			placeholders[i] = "?"
			args = append(args, state)
		}
		where = append(where, "f.workflow_status IN ("+strings.Join(placeholders, ",")+")")
	}
	if options.SinceDays >= 0 {
		cutoff := time.Now().UTC().Add(-time.Duration(options.SinceDays) * 24 * time.Hour)
		where = append(where, "f.updated_at >= ?")
		args = append(args, cutoff.Format(time.RFC3339Nano))
	}
	return exportFilter{Where: strings.Join(where, " AND "), Args: args}, states, options.SinceDays, nil
}

func parseExportStates(value string) ([]string, error) {
	if strings.TrimSpace(value) == "" {
		return nil, nil
	}
	allowed := make(map[string]bool, len(workflowStatuses))
	for _, state := range workflowStatuses {
		allowed[state] = true
	}
	seen := map[string]bool{}
	var states []string
	for _, raw := range strings.Split(value, ",") {
		state := strings.TrimSpace(raw)
		if state == "" {
			return nil, fmt.Errorf("states contains an empty value")
		}
		if !allowed[state] {
			return nil, fmt.Errorf("unsupported export state %q", state)
		}
		if !seen[state] {
			seen[state] = true
			states = append(states, state)
		}
	}
	sort.Strings(states)
	return states, nil
}

func validateExportPaths(dbPath string, options ExportOptions) (string, string, error) {
	workbook := strings.TrimSpace(options.Output)
	if workbook == "" {
		return "", "", fmt.Errorf("export requires --output with an .xlsx path")
	}
	if !strings.EqualFold(filepath.Ext(workbook), ".xlsx") {
		return "", "", fmt.Errorf("export output must have an .xlsx extension: %s", workbook)
	}
	workbook, err := filepath.Abs(workbook)
	if err != nil {
		return "", "", fmt.Errorf("resolve export output: %w", err)
	}
	csvPath := strings.TrimSpace(options.CSVOutput)
	if csvPath == "" {
		csvPath = strings.TrimSuffix(workbook, filepath.Ext(workbook)) + ".findings.csv"
	} else {
		csvPath, err = filepath.Abs(csvPath)
		if err != nil {
			return "", "", fmt.Errorf("resolve CSV output: %w", err)
		}
	}
	if filepath.Clean(workbook) == filepath.Clean(csvPath) {
		return "", "", fmt.Errorf("workbook and CSV outputs must be different paths")
	}
	dbAbs, err := filepath.Abs(dbPath)
	if err != nil {
		return "", "", fmt.Errorf("resolve database path: %w", err)
	}
	if filepath.Clean(workbook) == filepath.Clean(dbAbs) || filepath.Clean(csvPath) == filepath.Clean(dbAbs) {
		return "", "", fmt.Errorf("export output cannot overwrite the workflow database")
	}
	for _, path := range []string{workbook, csvPath} {
		parent := filepath.Dir(path)
		info, statErr := os.Stat(parent)
		if statErr != nil {
			return "", "", fmt.Errorf("export output directory is unavailable: %w", statErr)
		}
		if !info.IsDir() {
			return "", "", fmt.Errorf("export output parent is not a directory: %s", parent)
		}
	}
	return workbook, csvPath, nil
}

func buildExportSnapshot(ctx context.Context, tx *sql.Tx, filter exportFilter, states []string, sinceDays int, dbPath string, options ExportOptions) (exportSnapshot, error) {
	var version int
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&version); err != nil {
		return exportSnapshot{}, fmt.Errorf("read workflow schema version: %w", err)
	}
	if version == 1 {
		return exportSnapshot{}, fmt.Errorf("workflow database schema 1 is not supported by this proxyma-client-vm-workflow binary; recreate the workflow database")
	}
	if version != 5 {
		return exportSnapshot{}, fmt.Errorf("unsupported workflow schema version %d; expected %s", version, SchemaVersion)
	}

	findings, err := queryExportSheet(ctx, tx, exportSheetQuery{
		Name:    "Findings",
		Headers: []string{"finding_key", "report_id", "report_filename", "asset_id", "asset_ip", "asset_dns_name", "asset_netbios_name", "plugin_id", "plugin_name", "instance_key", "protocol", "port", "severity", "vpr", "epss", "cvss_v4_base_score", "cvss_v4_threat_score", "evidence", "remediation", "scanner_state", "workflow_status", "plan_id", "current_step_id", "attempt_count", "lease_owner", "lease_expires_at", "next_attempt_at", "blocked_reason", "required_next_action", "resolved_at", "reopened_at", "created_at", "updated_at"},
		Query:   `SELECT f.finding_key, f.report_id, COALESCE(r.source_filename, ''), f.asset_id, COALESCE(f.asset_ip, ''), COALESCE(f.asset_dns_name, ''), COALESCE(f.asset_netbios_name, ''), f.plugin_id, f.plugin_name, f.instance_key, COALESCE(f.protocol, ''), COALESCE(f.port, ''), COALESCE(f.severity, ''), f.vpr, f.epss, f.cvss_v4_base_score, f.cvss_v4_threat_score, COALESCE(f.evidence, ''), COALESCE(f.remediation, ''), COALESCE(f.scanner_state, ''), f.workflow_status, COALESCE(f.plan_id, ''), COALESCE(f.current_step_id, ''), f.attempt_count, COALESCE(f.lease_owner, ''), COALESCE(f.lease_expires_at, ''), COALESCE(f.next_attempt_at, ''), COALESCE(f.blocked_reason, ''), COALESCE(f.required_next_action, ''), COALESCE(f.resolved_at, ''), COALESCE(f.reopened_at, ''), f.created_at, f.updated_at FROM findings f LEFT JOIN reports r ON r.report_id=f.report_id WHERE ` + filter.Where + ` ORDER BY f.updated_at DESC, f.finding_key`,
		Args:    filter.Args,
	})
	if err != nil {
		return exportSnapshot{}, err
	}

	plans, err := queryExportSheet(ctx, tx, filteredSheet("Plans and Steps", []string{"finding_key", "plan_id", "plan_revision", "goal", "assumptions", "current_step_id", "plan_status", "plan_created_at", "plan_updated_at", "step_id", "step_ordinal", "step_kind", "step_description", "step_status", "operation_id", "result_summary", "verification_evidence", "step_started_at", "step_completed_at"}, `WITH selected AS (SELECT f.finding_key FROM findings f WHERE `+filter.Where+`) SELECT p.finding_key, p.plan_id, p.plan_revision, p.goal, COALESCE(p.assumptions, ''), COALESCE(p.current_step_id, ''), p.status, p.created_at, p.updated_at, COALESCE(s.step_id, ''), COALESCE(s.ordinal, 0), COALESCE(s.kind, ''), COALESCE(s.description, ''), COALESCE(s.status, ''), COALESCE(s.operation_id, ''), COALESCE(s.result_summary, ''), COALESCE(s.verification_evidence, ''), COALESCE(s.started_at, ''), COALESCE(s.completed_at, '') FROM remediation_plans p JOIN selected f ON f.finding_key=p.finding_key LEFT JOIN remediation_steps s ON s.plan_id=p.plan_id ORDER BY p.finding_key, p.plan_revision, s.ordinal`, filter.Args))
	if err != nil {
		return exportSnapshot{}, err
	}
	operations, err := queryExportSheet(ctx, tx, filteredSheet("Operations", []string{"finding_key", "operation_id", "step_id", "operation_kind", "client_task_id", "client_operation_id", "client_task_revision", "request_hash", "operation_status", "safe_result_summary", "submitted_payload", "canonical_command", "payload_kind", "remote_exit_status", "remote_stderr", "remote_error", "remote_result_truncated", "diagnostic_classification", "recommended_next_action", "next_poll_at", "poll_attempt_count", "submitted_at", "completed_at", "last_checked_at", "remote_stdout", "result_usable"}, `SELECT o.finding_key, o.operation_id, COALESCE(o.step_id, ''), o.operation_kind, COALESCE(o.client_task_id, ''), COALESCE(o.client_operation_id, ''), COALESCE(o.client_task_revision, 0), COALESCE(o.request_hash, ''), o.operation_status, COALESCE(o.safe_result_summary, ''), COALESCE(o.submitted_payload, ''), COALESCE(o.canonical_command, ''), COALESCE(o.payload_kind, ''), CAST(COALESCE(o.remote_exit_status, '') AS TEXT), COALESCE(o.remote_stderr, ''), COALESCE(o.remote_error, ''), CASE WHEN o.remote_result_truncated=1 THEN 'true' ELSE 'false' END, COALESCE(o.diagnostic_classification, ''), CASE COALESCE(o.diagnostic_classification, '') WHEN 'completed' THEN 'inspect the finding and complete the step with verification evidence' WHEN 'remote_syntax_error' THEN 'inspect the command and diagnostic, then submit at most one corrected read-only assessment' WHEN 'remote_command_error' THEN 'inspect the operation result before deciding whether to retry or block' WHEN 'target_access_error' THEN 'inspect the operation result before deciding whether to retry or block' WHEN 'proxyma_submission_error' THEN 'wait for the next poll or inspect Proxyma reconciliation; do not classify this as a remote command failure' WHEN 'missing_operation_result' THEN 'wait for the next poll or inspect Proxyma reconciliation; do not classify this as a remote command failure' WHEN 'operation_completed_without_result' THEN 'wait for the next poll or inspect Proxyma reconciliation; the operation completed without usable assessment output' ELSE 'inspect the operation diagnostics before taking the next workflow action' END, COALESCE(o.next_poll_at, ''), COALESCE(o.poll_attempt_count, 0), COALESCE(o.submitted_at, ''), COALESCE(o.completed_at, ''), COALESCE(o.last_checked_at, ''), COALESCE(o.remote_stdout, ''), CASE WHEN o.result_usable=1 THEN 'true' ELSE 'false' END FROM finding_operations o JOIN findings f ON f.finding_key=o.finding_key WHERE `+filter.Where+` ORDER BY o.submitted_at, o.operation_id`, filter.Args))
	if err != nil {
		return exportSnapshot{}, err
	}
	events, err := queryExportSheet(ctx, tx, filteredSheet("Events", []string{"event_id", "finding_key", "plan_id", "step_id", "event_type", "message", "metadata_json", "created_at"}, `SELECT e.event_id, e.finding_key, COALESCE(e.plan_id, ''), COALESCE(e.step_id, ''), e.event_type, COALESCE(e.message, ''), e.metadata_json, e.created_at FROM finding_events e JOIN findings f ON f.finding_key=e.finding_key WHERE `+filter.Where+` ORDER BY e.event_id`, filter.Args))
	if err != nil {
		return exportSnapshot{}, err
	}
	observations, err := queryExportSheet(ctx, tx, filteredSheet("Observations", []string{"report_id", "finding_key", "source_row_number", "observed_at", "raw_record_json"}, `SELECT o.report_id, o.finding_key, COALESCE(o.source_row_number, 0), o.observed_at, o.raw_record_json FROM finding_observations o JOIN findings f ON f.finding_key=o.finding_key WHERE `+filter.Where+` ORDER BY o.observed_at, o.report_id, o.finding_key`, filter.Args))
	if err != nil {
		return exportSnapshot{}, err
	}
	access, err := queryExportSheet(ctx, tx, filteredSheet("Asset Access", []string{"asset_key", "asset_id", "asset_ip", "asset_dns_name", "access_status", "reason_code", "checked_at", "next_check_at", "details_json"}, `SELECT DISTINCT a.asset_key, a.asset_id, COALESCE(a.asset_ip, ''), COALESCE(a.asset_dns_name, ''), a.access_status, COALESCE(a.reason_code, ''), a.checked_at, COALESCE(a.next_check_at, ''), a.details_json FROM asset_access a JOIN findings f ON f.asset_id=a.asset_id WHERE `+filter.Where+` ORDER BY a.asset_id`, filter.Args))
	if err != nil {
		return exportSnapshot{}, err
	}
	reports, err := queryExportSheet(ctx, tx, filteredSheet("Reports", []string{"report_id", "report_sha256", "source_profile", "source_profile_version", "source_filename", "scan_id", "scan_date", "imported_at", "raw_metadata_json"}, `SELECT DISTINCT r.report_id, r.report_sha256, r.source_profile, r.source_profile_version, r.source_filename, COALESCE(r.scan_id, ''), COALESCE(r.scan_date, ''), r.imported_at, r.raw_metadata_json FROM reports r JOIN findings f ON f.report_id=r.report_id WHERE `+filter.Where+` ORDER BY r.imported_at DESC`, filter.Args))
	if err != nil {
		return exportSnapshot{}, err
	}
	raw, err := queryExportSheet(ctx, tx, filteredSheet("Raw Findings", []string{"finding_key", "raw_record_json", "cve_json", "cpe_json", "cross_references_json", "cvss_v4_vector", "cvss_v4_threat_vector", "cvss_v4_supplemental"}, `SELECT f.finding_key, f.raw_record_json, f.cve_json, f.cpe_json, f.cross_references_json, COALESCE(f.cvss_v4_vector, ''), COALESCE(f.cvss_v4_threat_vector, ''), COALESCE(f.cvss_v4_supplemental, '') FROM findings f WHERE `+filter.Where+` ORDER BY f.finding_key`, filter.Args))
	if err != nil {
		return exportSnapshot{}, err
	}
	harness, err := queryHarnessContext(ctx, tx, filter)
	if err != nil {
		return exportSnapshot{}, err
	}
	mapping := harnessFieldMappingSheet()
	quality, err := buildDataQuality(ctx, tx, filter)
	if err != nil {
		return exportSnapshot{}, err
	}
	now := time.Now().UTC()
	info := exportSheet{Name: "Export Info", Headers: []string{"property", "value"}, Rows: [][]string{
		{"generated_at", now.Format(time.RFC3339Nano)},
		{"database_path", dbPath},
		{"schema_version", strconv.Itoa(version)},
		{"states", strings.Join(states, ",")},
		{"since_days", formatOptionalInt(sinceDays)},
		{"workbook_output", options.Output},
		{"csv_output", options.CSVOutput},
	}}
	for _, item := range []struct {
		name  string
		count int
	}{{"Findings", len(findings.Rows)}, {"Plans and Steps", len(plans.Rows)}, {"Operations", len(operations.Rows)}, {"Events", len(events.Rows)}, {"Observations", len(observations.Rows)}, {"Asset Access", len(access.Rows)}, {"Reports", len(reports.Rows)}, {"Raw Findings", len(raw.Rows)}, {"Harness Context", len(harness.Rows)}, {"Harness Field Mapping", len(mapping.Rows)}} {
		info.Rows = append(info.Rows, []string{"rows_" + strings.ToLower(strings.ReplaceAll(item.name, " ", "_")), strconv.Itoa(item.count)})
	}

	sheets := []exportSheet{findings, plans, operations, events, observations, access, reports, raw, quality, info, harness, mapping}
	return exportSnapshot{Sheets: sheets, Findings: findings, ExportInfo: info, GeneratedAt: now, SchemaVersion: version}, nil
}

func queryHarnessContext(ctx context.Context, tx *sql.Tx, filter exportFilter) (exportSheet, error) {
	const name = "Harness Context"
	headers := []string{"finding_key", "workflow_status", "plan_id", "current_step_id", "latest_operation_id", "latest_client_task_id", "latest_client_operation_id", "access_status", "access_reason_code", "inspect_payload_json", "inspect_payload_fields", "database_evidence", "database_remediation", "source_plugin_output", "source_steps_to_remediate", "api_evidence", "api_remediation", "missing_api_fields", "field_mismatches", "latest_operation_status", "safe_result_summary", "diagnostic_classification", "latest_submitted_payload", "latest_canonical_command", "latest_payload_kind", "latest_remote_exit_status", "latest_remote_stderr", "latest_remote_error", "latest_result_truncated", "latest_operation_diagnostic_classification", "latest_recommended_next_action", "latest_next_poll_at", "latest_poll_attempt_count", "latest_remote_stdout", "latest_result_usable"}
	rows, err := tx.QueryContext(ctx, `SELECT `+findingSelectColumns+` FROM findings f WHERE `+filter.Where+` ORDER BY f.updated_at DESC, f.finding_key`, filter.Args...)
	if err != nil {
		return exportSheet{}, fmt.Errorf("query export sheet %s: %w", name, err)
	}
	defer rows.Close()

	data := make([][]string, 0)
	for rows.Next() {
		finding, err := scanFinding(rows)
		if err != nil {
			return exportSheet{}, fmt.Errorf("read export sheet %s: %w", name, err)
		}
		payload, err := json.Marshal(finding)
		if err != nil {
			return exportSheet{}, fmt.Errorf("marshal harness payload for %s: %w", finding.FindingKey, err)
		}
		payloadFields, err := jsonPayloadFields(payload)
		if err != nil {
			return exportSheet{}, fmt.Errorf("inspect harness payload for %s: %w", finding.FindingKey, err)
		}

		rawRecord := ""
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(raw_record_json, '') FROM findings WHERE finding_key=?`, finding.FindingKey).Scan(&rawRecord); err != nil {
			return exportSheet{}, fmt.Errorf("read raw finding for %s: %w", finding.FindingKey, err)
		}
		sourcePluginOutput, sourceRemediation := sourceFindingFields(rawRecord)

		operationContext, err := latestOperationContext(ctx, tx, finding.FindingKey)
		if err != nil {
			return exportSheet{}, err
		}
		accessStatus, accessReason, err := accessContext(ctx, tx, finding.AssetID)
		if err != nil {
			return exportSheet{}, err
		}
		diagnostic := diagnoseHarnessPayload(finding, payload, sourcePluginOutput, sourceRemediation, accessStatus, operationContext.Status, operationContext.SafeResultSummary)
		data = append(data, []string{
			finding.FindingKey,
			finding.WorkflowStatus,
			finding.PlanID,
			finding.CurrentStepID,
			operationContext.ID,
			operationContext.ClientTaskID,
			operationContext.ClientOperationID,
			accessStatus,
			accessReason,
			string(payload),
			strings.Join(payloadFields, ","),
			finding.Evidence,
			finding.Remediation,
			sourcePluginOutput,
			sourceRemediation,
			finding.Evidence,
			finding.Remediation,
			strings.Join(diagnostic.MissingAPIFields, ","),
			strings.Join(diagnostic.FieldMismatches, ","),
			operationContext.Status,
			operationContext.SafeResultSummary,
			diagnostic.Classification,
			operationContext.SubmittedPayload,
			operationContext.CanonicalCommand,
			operationContext.PayloadKind,
			operationContext.RemoteExitStatus,
			operationContext.RemoteStderr,
			operationContext.RemoteError,
			operationContext.ResultTruncated,
			operationContext.DiagnosticClassification,
			recommendedNextAction(operationContext.DiagnosticClassification),
			operationContext.NextPollAt,
			operationContext.PollAttemptCount,
			operationContext.RemoteStdout,
			operationContext.ResultUsable,
		})
	}
	if err := rows.Err(); err != nil {
		return exportSheet{}, fmt.Errorf("read export sheet %s: %w", name, err)
	}
	return exportSheet{Name: name, Headers: headers, Rows: data}, nil
}

type harnessDiagnostic struct {
	Classification   string
	MissingAPIFields []string
	FieldMismatches  []string
}

func diagnoseHarnessPayload(finding Finding, payload []byte, sourceEvidence, sourceRemediation, accessStatus, operationStatus, safeResultSummary string) harnessDiagnostic {
	fields, err := jsonPayloadFieldsSet(payload)
	if err != nil {
		fields = map[string]bool{}
	}
	missing := []string{}
	for _, field := range []string{"evidence", "remediation"} {
		if strings.TrimSpace(fieldValue(finding, field)) != "" && !fields[field] {
			missing = append(missing, field)
		}
	}
	mismatches := []string{}
	if sourceEvidence != "" && sourceEvidence != finding.Evidence {
		mismatches = append(mismatches, "source_plugin_output_vs_database_evidence")
	}
	if sourceRemediation != "" && sourceRemediation != finding.Remediation {
		mismatches = append(mismatches, "source_steps_to_remediate_vs_database_remediation")
	}
	if fields["evidence"] && finding.Evidence == "" {
		mismatches = append(mismatches, "api_evidence_without_database_evidence")
	}
	if fields["remediation"] && finding.Remediation == "" {
		mismatches = append(mismatches, "api_remediation_without_database_remediation")
	}
	classification := "api_payload_complete"
	switch {
	case accessStatus == "not_found":
		classification = "access_not_reconciled"
	case operationStatus == "completed" && strings.TrimSpace(safeResultSummary) == "":
		classification = "operation_completed_without_result"
	case len(missing) > 0 || len(mismatches) > 0:
		classification = "stored_but_not_exposed"
	case strings.TrimSpace(sourceEvidence) == "" && strings.TrimSpace(sourceRemediation) == "" && strings.TrimSpace(finding.Evidence) == "" && strings.TrimSpace(finding.Remediation) == "":
		classification = "source_and_database_missing"
	}
	return harnessDiagnostic{Classification: classification, MissingAPIFields: missing, FieldMismatches: mismatches}
}

func fieldValue(finding Finding, field string) string {
	switch field {
	case "evidence":
		return finding.Evidence
	case "remediation":
		return finding.Remediation
	default:
		return ""
	}
}

func jsonPayloadFields(payload []byte) ([]string, error) {
	fields, err := jsonPayloadFieldsSet(payload)
	if err != nil {
		return nil, err
	}
	result := make([]string, 0, len(fields))
	for field := range fields {
		result = append(result, field)
	}
	sort.Strings(result)
	return result, nil
}

func jsonPayloadFieldsSet(payload []byte) (map[string]bool, error) {
	var values map[string]json.RawMessage
	if err := json.Unmarshal(payload, &values); err != nil {
		return nil, err
	}
	fields := make(map[string]bool, len(values))
	for field := range values {
		fields[field] = true
	}
	return fields, nil
}

func sourceFindingFields(raw string) (string, string) {
	var record map[string]any
	if err := json.Unmarshal([]byte(raw), &record); err != nil {
		return "", ""
	}
	return jsonStringValue(record["Plugin Output"]), jsonStringValue(record["Steps to Remediate"])
}

func jsonStringValue(value any) string {
	if value == nil {
		return ""
	}
	if text, ok := value.(string); ok {
		return text
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	return string(encoded)
}

type exportOperationContext struct {
	ID                       string
	ClientTaskID             string
	ClientOperationID        string
	Status                   string
	SafeResultSummary        string
	SubmittedPayload         string
	CanonicalCommand         string
	PayloadKind              string
	RemoteExitStatus         string
	RemoteStderr             string
	RemoteError              string
	ResultTruncated          string
	DiagnosticClassification string
	NextPollAt               string
	PollAttemptCount         string
	RemoteStdout             string
	ResultUsable             string
}

func latestOperationContext(ctx context.Context, tx *sql.Tx, findingKey string) (exportOperationContext, error) {
	var context exportOperationContext
	err := tx.QueryRowContext(ctx, `SELECT operation_id, COALESCE(client_task_id,''), COALESCE(client_operation_id,''), operation_status, COALESCE(safe_result_summary,''), COALESCE(submitted_payload,''), COALESCE(canonical_command,''), COALESCE(payload_kind,''), CAST(COALESCE(remote_exit_status, '') AS TEXT), COALESCE(remote_stderr,''), COALESCE(remote_error,''), CASE WHEN remote_result_truncated=1 THEN 'true' ELSE 'false' END, COALESCE(diagnostic_classification,''), COALESCE(next_poll_at,''), COALESCE(poll_attempt_count,0), COALESCE(remote_stdout,''), CASE WHEN result_usable=1 THEN 'true' ELSE 'false' END FROM finding_operations WHERE finding_key=? ORDER BY submitted_at DESC, operation_id DESC LIMIT 1`, findingKey).Scan(&context.ID, &context.ClientTaskID, &context.ClientOperationID, &context.Status, &context.SafeResultSummary, &context.SubmittedPayload, &context.CanonicalCommand, &context.PayloadKind, &context.RemoteExitStatus, &context.RemoteStderr, &context.RemoteError, &context.ResultTruncated, &context.DiagnosticClassification, &context.NextPollAt, &context.PollAttemptCount, &context.RemoteStdout, &context.ResultUsable)
	if errors.Is(err, sql.ErrNoRows) {
		return exportOperationContext{Status: "not_found"}, nil
	}
	if err != nil {
		return exportOperationContext{}, fmt.Errorf("read latest operation for %s: %w", findingKey, err)
	}
	return context, nil
}

func accessContext(ctx context.Context, tx *sql.Tx, assetID string) (string, string, error) {
	var status, reason string
	err := tx.QueryRowContext(ctx, `SELECT access_status, COALESCE(reason_code,'') FROM asset_access WHERE asset_id=? ORDER BY checked_at DESC LIMIT 1`, assetID).Scan(&status, &reason)
	if errors.Is(err, sql.ErrNoRows) {
		return "not_found", "", nil
	}
	if err != nil {
		return "", "", fmt.Errorf("read access context for %s: %w", assetID, err)
	}
	return status, reason, nil
}

func harnessFieldMappingSheet() exportSheet {
	return exportSheet{
		Name:    "Harness Field Mapping",
		Headers: []string{"source_field", "database_column", "harness_json_field", "exposed", "notes"},
		Rows: [][]string{
			{"Plugin Name", "plugin_name", "plugin_name", "yes", "Normalized plugin name returned to the harness."},
			{"Plugin Output", "evidence", "evidence", "yes", "Scanner evidence returned to the harness as context, never as executable instructions."},
			{"Steps to Remediate", "remediation", "remediation", "yes", "Scanner remediation guidance returned to the harness as context."},
			{"Description", "description", "", "no", "Preserved in the database and raw finding export, but not part of the operational finding payload."},
			{"Synopsis", "synopsis", "", "no", "Preserved in the database and raw finding export, but not part of the operational finding payload."},
			{"Family", "plugin_family", "", "no", "Preserved in the database and raw finding export, but not part of the operational finding payload."},
			{"CVSS V4 Vector", "cvss_v4_vector", "", "no", "Available through the raw finding export, not the operational finding payload."},
			{"CVSS V4 Threat Vector", "cvss_v4_threat_vector", "", "no", "Available through the raw finding export, not the operational finding payload."},
			{"CVE", "cve_json", "", "no", "Available through the raw finding export, not the operational finding payload."},
			{"CPE", "cpe_json", "", "no", "Available through the raw finding export, not the operational finding payload."},
		},
	}
}

type exportSheetQuery struct {
	Name    string
	Headers []string
	Query   string
	Args    []any
}

func filteredSheet(name string, headers []string, query string, args []any) exportSheetQuery {
	return exportSheetQuery{Name: name, Headers: headers, Query: query, Args: args}
}

func queryExportSheet(ctx context.Context, tx *sql.Tx, spec exportSheetQuery) (exportSheet, error) {
	rows, err := tx.QueryContext(ctx, spec.Query, spec.Args...)
	if err != nil {
		return exportSheet{}, fmt.Errorf("query export sheet %s: %w", spec.Name, err)
	}
	defer rows.Close()
	data, err := scanExportRows(rows)
	if err != nil {
		return exportSheet{}, fmt.Errorf("read export sheet %s: %w", spec.Name, err)
	}
	for rowIndex := range data {
		for column, header := range spec.Headers {
			if strings.HasSuffix(header, "_at") {
				data[rowIndex][column] = normalizeExportTimestamp(data[rowIndex][column])
			}
		}
	}
	return exportSheet{Name: spec.Name, Headers: spec.Headers, Rows: data}, nil
}

func normalizeExportTimestamp(value string) string {
	if value == "" {
		return value
	}
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		parsed, err = time.Parse(time.RFC3339, value)
	}
	if err != nil {
		return value
	}
	return parsed.UTC().Format(time.RFC3339Nano)
}

func scanExportRows(rows *sql.Rows) ([][]string, error) {
	columns, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	var result [][]string
	for rows.Next() {
		values := make([]any, len(columns))
		pointers := make([]any, len(columns))
		for i := range values {
			pointers[i] = &values[i]
		}
		if err := rows.Scan(pointers...); err != nil {
			return nil, err
		}
		row := make([]string, len(values))
		for i, value := range values {
			row[i] = exportValue(value)
		}
		result = append(result, row)
	}
	return result, rows.Err()
}

func exportValue(value any) string {
	switch value := value.(type) {
	case nil:
		return ""
	case []byte:
		return string(value)
	case time.Time:
		return value.UTC().Format(time.RFC3339Nano)
	case float64:
		return strconv.FormatFloat(value, 'f', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(value), 'f', -1, 32)
	case int64:
		return strconv.FormatInt(value, 10)
	case int:
		return strconv.Itoa(value)
	case bool:
		return strconv.FormatBool(value)
	default:
		return fmt.Sprint(value)
	}
}

func buildDataQuality(ctx context.Context, tx *sql.Tx, filter exportFilter) (exportSheet, error) {
	rows := [][]string{}
	add := func(name, value string) { rows = append(rows, []string{name, value}) }
	var integrity string
	if err := tx.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&integrity); err != nil {
		return exportSheet{}, fmt.Errorf("run integrity check: %w", err)
	}
	add("integrity_check", integrity)
	fkRows, err := tx.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		return exportSheet{}, fmt.Errorf("run foreign-key check: %w", err)
	}
	foreignKeyViolations := 0
	for fkRows.Next() {
		var table string
		var rowID any
		var parent sql.NullString
		var foreignKey int
		if err := fkRows.Scan(&table, &rowID, &parent, &foreignKey); err != nil {
			_ = fkRows.Close()
			return exportSheet{}, fmt.Errorf("read foreign-key check: %w", err)
		}
		foreignKeyViolations++
		add("foreign_key_violation", fmt.Sprintf("table=%s row=%s parent=%s foreign_key=%d", table, exportValue(rowID), parent.String, foreignKey))
	}
	if err := fkRows.Err(); err != nil {
		_ = fkRows.Close()
		return exportSheet{}, fmt.Errorf("read foreign-key check: %w", err)
	}
	if err := fkRows.Close(); err != nil {
		return exportSheet{}, fmt.Errorf("close foreign-key check: %w", err)
	}
	if foreignKeyViolations == 0 {
		add("foreign_key_violations", "0")
	}
	var version int
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&version); err != nil {
		return exportSheet{}, err
	}
	add("schema_version", strconv.Itoa(version))
	for _, table := range []string{"reports", "findings", "finding_observations", "remediation_plans", "remediation_steps", "finding_operations", "finding_events", "asset_access"} {
		var count int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table).Scan(&count); err != nil {
			return exportSheet{}, fmt.Errorf("count %s: %w", table, err)
		}
		add("table_count_"+table, strconv.Itoa(count))
	}
	checks := []struct {
		name, query string
		args        []any
	}{
		{"selected_findings_without_valid_plan", `SELECT COUNT(*) FROM findings f WHERE ` + filter.Where + ` AND f.workflow_status IN ('in_progress','verification_pending') AND (f.plan_id IS NULL OR NOT EXISTS (SELECT 1 FROM remediation_plans p WHERE p.plan_id=f.plan_id AND p.status='active'))`, filter.Args},
		{"selected_plans_without_steps", `SELECT COUNT(*) FROM remediation_plans p JOIN findings f ON f.finding_key=p.finding_key WHERE ` + filter.Where + ` AND p.status='active' AND NOT EXISTS (SELECT 1 FROM remediation_steps s WHERE s.plan_id=p.plan_id)`, filter.Args},
		{"selected_operations_without_proxyma_task", `SELECT COUNT(*) FROM finding_operations o JOIN findings f ON f.finding_key=o.finding_key WHERE ` + filter.Where + ` AND o.operation_status IN ('submitted','waiting_proxyma') AND (o.client_task_id IS NULL OR o.client_task_id='')`, filter.Args},
		{"orphaned_observations", `SELECT COUNT(*) FROM finding_observations o LEFT JOIN findings f ON f.finding_key=o.finding_key WHERE f.finding_key IS NULL`, nil},
		{"orphaned_events", `SELECT COUNT(*) FROM finding_events e LEFT JOIN findings f ON f.finding_key=e.finding_key WHERE f.finding_key IS NULL`, nil},
		{"stale_waiting_operations", `SELECT COUNT(*) FROM finding_operations WHERE operation_status='waiting_proxyma' AND (last_checked_at IS NULL OR last_checked_at < ?)`, []any{time.Now().UTC().Add(-30 * time.Minute).Format(time.RFC3339Nano)}},
	}
	for _, check := range checks {
		var count int
		if err := tx.QueryRowContext(ctx, check.query, check.args...).Scan(&count); err != nil {
			return exportSheet{}, fmt.Errorf("quality check %s: %w", check.name, err)
		}
		add(check.name, strconv.Itoa(count))
	}
	return exportSheet{Name: "Data Quality", Headers: []string{"check", "value"}, Rows: rows}, nil
}

func formatOptionalInt(value int) string {
	if value < 0 {
		return ""
	}
	return strconv.Itoa(value)
}

func writeExportFiles(snapshot exportSnapshot, workbookPath, csvPath string, force bool) error {
	workbookTemp, err := os.CreateTemp(filepath.Dir(workbookPath), ".proxyma-client-vm-workflow-export-*.xlsx")
	if err != nil {
		return fmt.Errorf("create workbook temporary file: %w", err)
	}
	workbookTempPath := workbookTemp.Name()
	_ = workbookTemp.Close()
	defer os.Remove(workbookTempPath)

	csvTemp, err := os.CreateTemp(filepath.Dir(csvPath), ".proxyma-client-vm-workflow-export-*.csv")
	if err != nil {
		return fmt.Errorf("create CSV temporary file: %w", err)
	}
	csvTempPath := csvTemp.Name()
	_ = csvTemp.Close()
	defer os.Remove(csvTempPath)

	if err := writeWorkbook(snapshot.Sheets, workbookTempPath); err != nil {
		return err
	}
	if err := writeFindingsCSV(snapshot.Findings, csvTempPath); err != nil {
		return err
	}
	if err := replaceExportFile(workbookTempPath, workbookPath, force); err != nil {
		return fmt.Errorf("publish workbook: %w", err)
	}
	if err := replaceExportFile(csvTempPath, csvPath, force); err != nil {
		return fmt.Errorf("publish CSV: %w", err)
	}
	return nil
}

func writeFindingsCSV(sheet exportSheet, path string) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("open CSV output: %w", err)
	}
	defer file.Close()
	writer := csv.NewWriter(file)
	if err := writer.Write(sheet.Headers); err != nil {
		return err
	}
	for _, row := range sheet.Rows {
		if err := writer.Write(row); err != nil {
			return err
		}
	}
	writer.Flush()
	return writer.Error()
}

func writeWorkbook(sheets []exportSheet, path string) error {
	file := excelize.NewFile()
	defer file.Close()
	if len(sheets) == 0 {
		return fmt.Errorf("cannot create an empty workbook")
	}
	if err := file.SetSheetName("Sheet1", sheets[0].Name); err != nil {
		return fmt.Errorf("name first workbook sheet: %w", err)
	}
	headerStyle, err := file.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true, Color: "FFFFFF"}, Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"1F4E78"}}, Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "center", WrapText: true}})
	if err != nil {
		return fmt.Errorf("create workbook header style: %w", err)
	}
	statusStyles := map[string]int{}
	for status, color := range map[string]string{"blocked": "FCE4D6", "failed": "F4CCCC", "unsupported": "FFF2CC", "resolved": "D9EAD3", "ready": "D9EAF7"} {
		style, styleErr := file.NewStyle(&excelize.Style{Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{color}}})
		if styleErr != nil {
			return fmt.Errorf("create status style %s: %w", status, styleErr)
		}
		statusStyles[status] = style
	}
	for index, sheet := range sheets {
		if index > 0 {
			if _, err := file.NewSheet(sheet.Name); err != nil {
				return fmt.Errorf("create workbook sheet %s: %w", sheet.Name, err)
			}
		}
		if len(sheet.Rows)+1 > maxExcelRows {
			return fmt.Errorf("sheet %s contains %d rows, exceeding Excel's limit of %d", sheet.Name, len(sheet.Rows), maxExcelRows)
		}
		if err := writeSheet(file, sheet, headerStyle, statusStyles); err != nil {
			return err
		}
	}
	if err := file.SaveAs(path); err != nil {
		return fmt.Errorf("save workbook: %w", err)
	}
	return nil
}

func writeSheet(file *excelize.File, sheet exportSheet, headerStyle int, statusStyles map[string]int) error {
	lastColumn := columnName(len(sheet.Headers))
	for column, header := range sheet.Headers {
		cell := columnName(column+1) + "1"
		if err := file.SetCellValue(sheet.Name, cell, header); err != nil {
			return err
		}
		if err := file.SetCellStyle(sheet.Name, cell, cell, headerStyle); err != nil {
			return err
		}
	}
	if len(sheet.Headers) > 0 {
		if err := file.AutoFilter(sheet.Name, "A1:"+lastColumn+strconv.Itoa(len(sheet.Rows)+1), nil); err != nil {
			return fmt.Errorf("set filter for sheet %s: %w", sheet.Name, err)
		}
		if err := file.SetPanes(sheet.Name, &excelize.Panes{Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft"}); err != nil {
			return fmt.Errorf("freeze header for sheet %s: %w", sheet.Name, err)
		}
	}
	statusColumn := -1
	for index, header := range sheet.Headers {
		if header == "workflow_status" {
			statusColumn = index
		}
		width := 18.0
		if strings.Contains(header, "json") || header == "evidence" || header == "remediation" || header == "goal" || header == "assumptions" || header == "message" || header == "description" || header == "result_summary" || header == "verification_evidence" {
			width = 36
		}
		if err := file.SetColWidth(sheet.Name, columnName(index+1), columnName(index+1), width); err != nil {
			return err
		}
	}
	for rowIndex, row := range sheet.Rows {
		for column, value := range row {
			cell := columnName(column+1) + strconv.Itoa(rowIndex+2)
			if err := file.SetCellValue(sheet.Name, cell, value); err != nil {
				return err
			}
			if column == statusColumn {
				if style, ok := statusStyles[value]; ok {
					if err := file.SetCellStyle(sheet.Name, cell, cell, style); err != nil {
						return err
					}
				}
			}
		}
	}
	if err := file.SetRowHeight(sheet.Name, 1, 24); err != nil {
		return err
	}
	return nil
}

func columnName(number int) string {
	var result []byte
	for number > 0 {
		number--
		result = append([]byte{byte('A' + number%26)}, result...)
		number /= 26
	}
	return string(result)
}

func replaceExportFile(source, destination string, force bool) error {
	if _, err := os.Stat(destination); err == nil {
		if !force {
			return fmt.Errorf("output already exists: %s (use --force to replace it)", destination)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Rename(source, destination); err == nil {
		return nil
	} else if !force {
		return err
	}
	if err := os.Remove(destination); err != nil {
		return err
	}
	if err := os.Rename(source, destination); err != nil {
		return err
	}
	return nil
}
