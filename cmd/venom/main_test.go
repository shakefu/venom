package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

// TestRunPrintsErrorOnce verifies cli@VenomCli::ERROR: a failing command
// prints its error exactly once on standard error, without cobra's "Error: "
// line or usage block, and yields exit code 1.
func TestRunPrintsErrorOnce(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "does-not-exist")

	tests := []struct {
		name string
		args []string
		want string // substring the single error line must contain
	}{
		{
			name: "runtime_failure_from_generate",
			args: []string{"generate", missing},
			want: "gen: parsing directory",
		},
		{
			name: "too_many_arguments",
			args: []string{"generate", "a", "b"},
			want: "accepts at most 1 arg(s), received 2",
		},
		{
			name: "unknown_flag",
			args: []string{"generate", "--nope"},
			want: "unknown flag: --nope",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run(tt.args, &stdout, &stderr)

			if code != 1 {
				t.Errorf("exit code = %d, want 1", code)
			}
			if stdout.Len() != 0 {
				t.Errorf("stdout = %q, want empty", stdout.String())
			}
			got := stderr.String()
			if !strings.HasSuffix(got, "\n") || strings.Count(got, "\n") != 1 {
				t.Errorf("stderr = %q, want exactly one line", got)
			}
			if n := strings.Count(got, tt.want); n != 1 {
				t.Errorf("stderr = %q, want %q exactly once, found %d", got, tt.want, n)
			}
			if strings.Contains(got, "Usage:") {
				t.Errorf("stderr = %q, want no usage block", got)
			}
			if strings.HasPrefix(got, "Error: ") {
				t.Errorf("stderr = %q, want the bare error without cobra's prefix", got)
			}
		})
	}
}

// TestRunSucceeds verifies cli@VenomCli::RETURN: a successful root command
// yields exit code 0 and writes nothing to standard error.
func TestRunSucceeds(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"--help"}, &stdout, &stderr); code != 0 {
		t.Errorf("exit code = %d, want 0", code)
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr = %q, want empty", stderr.String())
	}
	if !strings.Contains(stdout.String(), "Venom CLI code generator") {
		t.Errorf("stdout = %q, want the root help", stdout.String())
	}
}
