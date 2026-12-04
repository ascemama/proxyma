ALTER TABLE finding_operations ADD COLUMN submitted_payload TEXT;
ALTER TABLE finding_operations ADD COLUMN canonical_command TEXT;
ALTER TABLE finding_operations ADD COLUMN payload_kind TEXT;
ALTER TABLE finding_operations ADD COLUMN remote_exit_status INTEGER;
ALTER TABLE finding_operations ADD COLUMN remote_stderr TEXT;
ALTER TABLE finding_operations ADD COLUMN remote_error TEXT;
ALTER TABLE finding_operations ADD COLUMN remote_result_truncated INTEGER NOT NULL DEFAULT 0;
ALTER TABLE finding_operations ADD COLUMN diagnostic_classification TEXT;
