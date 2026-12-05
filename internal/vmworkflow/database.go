package vmworkflow

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

type Database struct {
	DB   *sql.DB
	Path string
}

func OpenDatabase(path string) (*Database, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil, fmt.Errorf("database path is required")
	}
	if dir := filepath.Dir(path); dir != "." {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return nil, fmt.Errorf("create database directory: %w", err)
		}
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open workflow database: %w", err)
	}
	d := &Database{DB: db, Path: path}
	for _, pragma := range []string{"PRAGMA foreign_keys = ON", "PRAGMA journal_mode = WAL", "PRAGMA busy_timeout = 5000"} {
		if _, err := db.Exec(pragma); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("configure workflow database: %w", err)
		}
	}
	if err := d.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return d, nil
}

// OpenReadOnlyDatabase opens an existing workflow database without applying
// migrations or changing any persistent SQLite settings. Export and other
// diagnostic readers use this path so inspection cannot create or modify the
// workflow database.
func OpenReadOnlyDatabase(path string) (*Database, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil, fmt.Errorf("database path is required")
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("open read-only workflow database: %w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("workflow database is not a regular file: %s", path)
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve workflow database path: %w", err)
	}
	dsn := (&url.URL{Scheme: "file", Path: filepath.ToSlash(absPath), RawQuery: "mode=ro"}).String()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open read-only workflow database: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	for _, pragma := range []string{"PRAGMA foreign_keys = ON", "PRAGMA query_only = ON", "PRAGMA busy_timeout = 5000"} {
		if _, err := db.Exec(pragma); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("configure read-only workflow database: %w", err)
		}
	}
	return &Database{DB: db, Path: absPath}, nil
}

func (d *Database) Close() error { return d.DB.Close() }

func (d *Database) migrate() error {
	if _, err := d.DB.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER PRIMARY KEY, description TEXT NOT NULL, applied_at TEXT NOT NULL)`); err != nil {
		return fmt.Errorf("create schema migrations: %w", err)
	}
	var version int
	if err := d.DB.QueryRow(`SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&version); err != nil {
		return fmt.Errorf("read workflow schema version: %w", err)
	}
	if version == 1 {
		return fmt.Errorf("workflow database schema 1 is not supported by this proxyma-client-vm-workflow binary; recreate the workflow database")
	}
	if version > 5 {
		return fmt.Errorf("workflow database schema %d is newer than this proxyma-client-vm-workflow binary", version)
	}
	if version == 0 {
		contents, err := migrationFS.ReadFile("migrations/001_vulnerability_management.sql")
		if err != nil {
			return fmt.Errorf("read workflow migration: %w", err)
		}
		tx, err := d.DB.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(string(contents)); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("apply workflow migration: %w", err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations(version, description, applied_at) VALUES (?, ?, ?)`, 2, "initial proxyma-client-vm-workflow schema", time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("record workflow migration: %w", err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit workflow migration: %w", err)
		}
	}
	if version < 3 {
		contents, err := migrationFS.ReadFile("migrations/002_operation_diagnostics.sql")
		if err != nil {
			return fmt.Errorf("read operation diagnostics migration: %w", err)
		}
		tx, err := d.DB.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(string(contents)); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("apply operation diagnostics migration: %w", err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations(version, description, applied_at) VALUES (?, ?, ?)`, 3, "operation payload and result diagnostics", time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("record operation diagnostics migration: %w", err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit operation diagnostics migration: %w", err)
		}
	}
	if version < 4 {
		contents, err := migrationFS.ReadFile("migrations/003_state_hardening.sql")
		if err != nil {
			return fmt.Errorf("read state hardening migration: %w", err)
		}
		tx, err := d.DB.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(string(contents)); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("apply state hardening migration: %w", err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations(version, description, applied_at) VALUES (?, ?, ?)`, 4, "workflow lease and polling state hardening", time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("record state hardening migration: %w", err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit state hardening migration: %w", err)
		}
	}
	if version < 5 {
		contents, err := migrationFS.ReadFile("migrations/004_operation_result_output.sql")
		if err != nil {
			return fmt.Errorf("read operation result output migration: %w", err)
		}
		tx, err := d.DB.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(string(contents)); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("apply operation result output migration: %w", err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations(version, description, applied_at) VALUES (?, ?, ?)`, 5, "bounded workflow operation result output", time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("record operation result output migration: %w", err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit operation result output migration: %w", err)
		}
	}
	return nil
}

func (d *Database) Integrity(ctx context.Context) (string, error) {
	var result string
	if err := d.DB.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&result); err != nil {
		return "", err
	}
	return result, nil
}
