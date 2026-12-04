package vmworkflow

import "testing"

func TestValidateOperationPayload(t *testing.T) {
	tests := []struct {
		name    string
		payload string
		wantErr bool
	}{
		{name: "posix command", payload: "stat -c '%u:%g:%a' /etc/example && sha256sum /etc/example"},
		{name: "powershell command", payload: "Get-Acl -LiteralPath 'C:\\example.conf' | Select-Object Owner"},
		{name: "ssh wrapper", payload: "ssh user@example stat /etc/example", wantErr: true},
		{name: "winrm wrapper", payload: "winrm user@example hostname", wantErr: true},
		{name: "winrs wrapper", payload: "winrs -r:example cmd /c ver", wantErr: true},
		{name: "command label", payload: "Command: stat /etc/example", wantErr: true},
		{name: "markdown", payload: "```\nstat /etc/example\n```", wantErr: true},
		{name: "natural language", payload: "For the specified finding, inspect the file and report the output.", wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := validateOperationPayload(test.payload)
			if (err != nil) != test.wantErr {
				t.Fatalf("validateOperationPayload(%q) error=%v, wantErr=%v", test.payload, err, test.wantErr)
			}
		})
	}
}
