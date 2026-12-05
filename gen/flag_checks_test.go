package gen

import (
	"strings"
	"testing"
)

const flagChecksHeader = `package main

import (
	"context"
	"time"

	"github.com/shakefu/venom"
)

var _ time.Duration

func main() { venom.Execute(serve) }

`

// Flag metadata that pflag or cobra would reject when the command tree is
// built, or on every run, is a generator error instead.
//
// yass: parameters@ParameterExtraction::ERROR[2]#096c3fcf
// yass: parameters@ParameterExtraction::ERROR[6]#d8b03917
// yass: parameters@ParameterExtraction::ERROR[8]#a2554b79
// yass: parameters@ParameterExtraction::ERROR[9]#4931cd44
// yass: parameters@ParameterExtraction::ERROR[10]#0d861646
// yass: parameters@ParameterExtraction::ERROR[11]#bf658642
func TestGenerateRejectsInvalidFlagMetadata(t *testing.T) {
	tests := []struct {
		name   string
		params string
		want   string
	}{
		{
			name:   "short_two_characters",
			params: "port int, // @short po",
			want:   `gen: main.serve: parameter "port": @short "po" must be exactly one ASCII character`,
		},
		{
			name:   "short_one_non_ascii_character",
			params: "port int, // @short é",
			want:   `gen: main.serve: parameter "port": @short "é" must be exactly one ASCII character`,
		},
		{
			name:   "short_on_live_parameter",
			params: "port *venom.Setting[int], // @short port",
			want:   `gen: main.serve: parameter "port": @short "port" must be exactly one ASCII character`,
		},
		{
			name:   "help_string",
			params: "help string, // @desc \"help text\"",
			want:   `gen: main.serve: parameter "help": flag name "help" needs type bool, got "string"; rename the parameter`,
		},
		{
			name:   "help_derived_from_capitalised_name",
			params: "Help int,",
			want:   `gen: main.serve: parameter "Help": flag name "help" needs type bool, got "int"; rename the parameter`,
		},
		{
			name:   "duplicate_flag_name",
			params: "httpPort int,\n\tHTTPPort int,",
			want:   `gen: main.serve: parameters "httpPort" and "HTTPPort" both derive the flag name "http-port"; rename one`,
		},
		{
			name:   "duplicate_flag_name_live_and_plain",
			params: "apiKey string,\n\tAPIKey *venom.Setting[string],",
			want:   `gen: main.serve: parameters "apiKey" and "APIKey" both derive the flag name "api-key"; rename one`,
		},
		{
			name:   "duplicate_shorthand",
			params: "port int, // @short p\n\thost string,\n\tpath string, // @short p",
			want:   `gen: main.serve: parameters "port" and "path" both use @short "p"`,
		},
		{
			name:   "duplicate_shorthand_within_one_field",
			params: "a, b int, // @short x",
			want:   `gen: main.serve: parameters "a" and "b" both use @short "x"`,
		},
		{
			name:   "first_failing_check_wins",
			params: "port int, // @short p\n\tpath string, // @short pp\n\tpeer string, // @short p",
			want:   `gen: main.serve: parameter "path": @short "pp" must be exactly one ASCII character`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := generateSources(t, map[string]string{"main.go": flagChecksHeader +
				"func serve(\n\tctx context.Context,\n\t" + tt.params + "\n) error {\n\treturn nil\n}\n"})
			if err == nil {
				t.Fatalf("Generate succeeded, want an error; generated:\n%s", out)
			}
			if err.Error() != tt.want {
				t.Errorf("error\n  got  %s\n  want %s", err, tt.want)
			}
			if out != "" {
				t.Errorf("a generated file was written despite the error:\n%s", out)
			}
		})
	}
}

// The checks leave valid flag metadata alone: a bool flag named help, one
// shorthand per parameter, an empty @short, and names shared between a flag
// and a positional argument, which is not a flag.
//
// yass: parameters@ParameterExtraction::RETURN[5]#6d6a1f00
func TestGenerateAcceptsValidFlagMetadata(t *testing.T) {
	out, err := generateSources(t, map[string]string{"main.go": flagChecksHeader + `func serve(
	ctx context.Context,
	help bool, // @desc "show help"
	port int, // @short p
	host string, // @short h
	wait time.Duration, // @short
	quiet bool,
	Quiet string, // @arg @short p
) error {
	return nil
}
`})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	for _, want := range []string{
		`{Name: "help", Type: "bool", FlagName: "help", Desc: "show help"},`,
		`{Name: "port", Type: "int", FlagName: "port", Short: "p"},`,
		`{Name: "host", Type: "string", FlagName: "host", Short: "h"},`,
		`{Name: "wait", Type: "time.Duration", FlagName: "wait"},`,
		`{Name: "Quiet", Type: "string", Position: 0, Cardinality: venom.ArgOptional},`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("generated file lacks %s:\n%s", want, out)
		}
	}
}
