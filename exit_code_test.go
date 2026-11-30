package venom

import (
	"errors"
	"fmt"
	"testing"
)

// codedError implements ExitCoder for tests.
type codedError struct {
	code int
	msg  string
}

func (e *codedError) Error() string  { return e.msg }
func (e *codedError) ErrorCode() int { return e.code }

// wrappingCodedError implements ExitCoder and wraps another error.
type wrappingCodedError struct {
	code  int
	inner error
}

func (e *wrappingCodedError) Error() string  { return "outer: " + e.inner.Error() }
func (e *wrappingCodedError) ErrorCode() int { return e.code }
func (e *wrappingCodedError) Unwrap() error  { return e.inner }

// TestErrorExitCode verifies the error-to-exit-code mapping in
// runtime@CommandCompletion and runtime@ExitCodePolicy.
func TestErrorExitCode(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want int
	}{
		{
			name: "command_succeeds_nil_error",
			err:  nil,
			want: 0,
		},
		{
			name: "command_fails_default_plain_error",
			err:  errors.New("boom"),
			want: 1,
		},
		{
			name: "command_fails_with_code_uses_error_code",
			err:  &codedError{code: 42, msg: "validation failed"},
			want: 42,
		},
		{
			name: "command_fails_with_code_zero_is_honoured",
			err:  &codedError{code: 0, msg: "zero exit"},
			want: 0,
		},
		{
			name: "command_fails_with_code_negative_is_passed_through",
			err:  &codedError{code: -1, msg: "negative"},
			want: -1,
		},
		{
			// Regression: a direct type assertion missed wrapped ExitCoders.
			name: "wrapped_coded_error_uses_error_code",
			err:  fmt.Errorf("wrap: %w", &codedError{code: 42, msg: "validation failed"}),
			want: 42,
		},
		{
			name: "doubly_wrapped_coded_error_uses_error_code",
			err:  fmt.Errorf("outer: %w", fmt.Errorf("inner: %w", &codedError{code: 7, msg: "deep"})),
			want: 7,
		},
		{
			name: "outermost_coded_error_wins_over_wrapped_one",
			err:  &wrappingCodedError{code: 3, inner: &codedError{code: 9, msg: "inner"}},
			want: 3,
		},
		{
			name: "joined_error_uses_first_coded_error",
			err:  errors.Join(errors.New("plain"), &codedError{code: 5, msg: "joined"}),
			want: 5,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := errorExitCode(tt.err)
			if got != tt.want {
				t.Errorf("errorExitCode(%v) = %d, want %d", tt.err, got, tt.want)
			}
		})
	}
}
