ALTER TABLE finding_operations ADD COLUMN next_poll_at TEXT;
ALTER TABLE finding_operations ADD COLUMN poll_attempt_count INTEGER NOT NULL DEFAULT 0;
