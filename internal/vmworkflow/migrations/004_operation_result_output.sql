ALTER TABLE finding_operations ADD COLUMN remote_stdout TEXT;
ALTER TABLE finding_operations ADD COLUMN result_usable INTEGER NOT NULL DEFAULT 0;
