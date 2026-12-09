package venom

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// executeErrorChildEnv makes this test binary act as a program calling
// App.Execute with a failing command, so a test can read its standard error.
const executeErrorChildEnv = "VENOM_TEST_EXECUTE_ERROR"

const executeErrorMessage = "--shutdown-timeout must be positive, got a very long explanation that would not fit on one line of an eighty column terminal"

const executeErrorMultiline = "first line stays lowercase\n\tsecond line:  keep  spacing\n\nlast"

func executeErrorCmd(ctx context.Context) error {
	if os.Getenv(executeErrorChildEnv) == "multiline" {
		return errors.New(executeErrorMultiline)
	}
	return errors.New(executeErrorMessage)
}

// TestExecutePrintsDispatchErrorOnce checks that an error a command returns
// reaches standard error once, exactly as the error gives it, and that a
// usage error carries fang's hint. Execute calls os.Exit, so the test runs
// itself again as a child process.
//
// yass: runtime@App.Execute::ERROR[2]#802ddd5d
// yass: runtime@App.Execute::SIDE-EFFECT[2]#0e0ced80
func TestExecutePrintsDispatchErrorOnce(t *testing.T) {
	if mode := os.Getenv(executeErrorChildEnv); mode != "" {
		Register(&FuncMeta{FullName: funcName(executeErrorCmd), CommandPath: []string{"fail"}})
		os.Args = []string{"myapp", "fail"}
		if mode == "usage" {
			os.Args = append(os.Args, "--nope")
		}
		New(WithName("myapp"), WithConfigPaths(t.TempDir())).Execute(executeErrorCmd)
		os.Exit(0) // not reached: Execute exits on the error
	}
	run := func(mode string) string {
		cmd := exec.Command(os.Args[0], "-test.run=^TestExecutePrintsDispatchErrorOnce$")
		cmd.Env = append(os.Environ(), executeErrorChildEnv+"="+mode)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
			t.Errorf("%s: exit = %v, want exit status 1", mode, err)
		}
		if stdout.Len() != 0 {
			t.Errorf("%s: stdout = %q, want nothing", mode, stdout.String())
		}
		return stderr.String()
	}

	// linesAbout returns the stderr lines that mention marker in any letter
	// case, so a recapitalised or repeated copy of the message is counted.
	linesAbout := func(stderr, marker string) []string {
		var lines []string
		for _, line := range strings.Split(stderr, "\n") {
			if strings.Contains(strings.ToLower(line), marker) {
				lines = append(lines, line)
			}
		}
		return lines
	}

	got := run("command")
	if lines := linesAbout(got, "shutdown-timeout"); len(lines) != 1 || lines[0] != "  "+executeErrorMessage {
		t.Errorf("stderr lines carrying the message = %q, want the one line %q\n%s", lines, "  "+executeErrorMessage, got)
	}
	if !strings.Contains(got, "ERROR") {
		t.Errorf("stderr lacks fang's error header:\n%s", got)
	}
	if strings.Contains(got, "for usage.") {
		t.Errorf("stderr carries the usage hint for an error that is not a usage error:\n%s", got)
	}

	got = run("multiline")
	want := "  first line stays lowercase\n  \tsecond line:  keep  spacing\n\n  last\n\n"
	if !strings.HasSuffix(got, want) {
		t.Errorf("stderr = %q, want it to end with the message lines unpadded: %q", got, want)
	}

	got = run("usage")
	if lines := linesAbout(got, "unknown flag"); len(lines) != 1 || lines[0] != "  unknown flag: --nope" {
		t.Errorf("stderr lines carrying the usage error = %q, want the one line %q\n%s", lines, "  unknown flag: --nope", got)
	}
	if !strings.Contains(got, "--help") || !strings.Contains(got, "for usage.") {
		t.Errorf("stderr lacks the usage hint:\n%s", got)
	}
}
