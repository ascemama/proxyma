package vmworkflow

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReadJSONFromStdin(t *testing.T) {
	setStdin(t, `{"finding_key":"finding:test","goal":"test","steps":[]}`)

	var input PlanInput
	if err := readJSON("-", &input); err != nil {
		t.Fatal(err)
	}
	if input.FindingKey != "finding:test" || input.Goal != "test" || input.Steps == nil {
		t.Fatalf("unexpected stdin JSON input: %#v", input)
	}
}

func TestPlanCreateAcceptsStdin(t *testing.T) {
	db := testDatabase(t)
	importVulnerabilityFixture(t, db)
	service := NewService(db, nil)
	claimed, err := service.Claim(t.Context(), "stdin-worker", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	setStdin(t, `{"finding_key":"`+claimed.FindingKey+`","goal":"stdin plan","worker_id":"stdin-worker","steps":[{"kind":"assessment","description":"verify the target"}]}`)

	var stdout, stderr bytes.Buffer
	if code := Run([]string{"--db", db.Path, "--input", "-", "plan", "create"}, &stdout, &stderr); code != 0 {
		t.Fatalf("plan create exit=%d stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	var response Envelope
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatalf("decode plan response: %v; output=%s", err, stdout.String())
	}
	if !response.OK {
		t.Fatalf("plan create failed: %#v", response)
	}
	var count int
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM remediation_plans WHERE finding_key=? AND status='active'`, claimed.FindingKey).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("active plan count=%d, want 1", count)
	}
}

func setStdin(t *testing.T, payload string) {
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	previous := os.Stdin
	os.Stdin = reader
	t.Cleanup(func() {
		os.Stdin = previous
		_ = reader.Close()
	})
	if _, err := writer.WriteString(payload); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestDecodeJSONRequiresOneValue(t *testing.T) {
	var input PlanInput
	if err := decodeJSON(strings.NewReader(`{"finding_key":"finding:test","goal":"test","steps":[]} {}`), &input); err == nil || !strings.Contains(err.Error(), "exactly one JSON value") {
		t.Fatalf("expected trailing JSON error, got %v", err)
	}
}

func TestImportAndRestoreRejectStdinInput(t *testing.T) {
	db := testDatabase(t)
	profile := filepath.Join("..", "..", "harness", "workflows", "vulnerability-management", "profiles", "nessus-detailed.json")
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{name: "import", args: []string{"--profile", profile, "import"}, want: "import requires a report path"},
		{name: "restore", args: []string{"restore"}, want: "restore requires a backup path"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"--db", db.Path, "--input", "-"}, tc.args...)
			var stdout, stderr bytes.Buffer
			if code := Run(args, &stdout, &stderr); code != 2 {
				t.Fatalf("exit=%d stdout=%s stderr=%s", code, stdout.String(), stderr.String())
			}
			if !strings.Contains(stdout.String(), tc.want) || !strings.Contains(stdout.String(), "--input - is supported only for JSON workflow input") {
				t.Fatalf("unexpected error output: %s", stdout.String())
			}
		})
	}
}
