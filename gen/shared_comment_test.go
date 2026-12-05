package gen

import (
	"strings"
	"testing"
)

const sharedCommentHeader = `package main

import (
	"context"

	"github.com/shakefu/venom"
)

func main() { venom.Execute(serve) }

`

// Two parameter fields beginning on one line would read the same comment, so
// the generator refuses instead of giving both the same annotations.
//
// yass: parameters@ParameterExtraction::ERROR[7]#7354443e
// yass: parameters@ParameterExtraction::ERROR[2]#096c3fcf
func TestGenerateRejectsSharedCommentLine(t *testing.T) {
	tests := []struct {
		name string
		fn   string
		want string
	}{
		{
			name: "two_fields_then_comment",
			fn: `func serve(ctx context.Context, a int, b string, // @short x
) error {
	return nil
}`,
			want: `gen: main.serve: parameters "a" and "b" both begin on line 11 and would share the annotations of one comment; declare each annotated parameter on its own line`,
		},
		{
			name: "one_line_signature",
			fn:   `func serve(host string, port int) error { return nil } // @desc "where to listen"`,
			want: `gen: main.serve: parameters "host" and "port" both begin on line 11 and would share the annotations of one comment; declare each annotated parameter on its own line`,
		},
		{
			name: "second_line_of_a_longer_list",
			fn: `func serve(
	ctx context.Context,
	verbose bool, // @short v
	x, y int, z string, // @arg
) error {
	return nil
}`,
			want: `gen: main.serve: parameters "x" and "z" both begin on line 14 and would share the annotations of one comment; declare each annotated parameter on its own line`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := generateSources(t, map[string]string{"main.go": sharedCommentHeader + tt.fn + "\n"})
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

// What a shared line still allows: one field declaring several names, a
// context.Context beside one annotated parameter, and a comment that carries
// no parameter annotation.
//
// yass: parameters@ParameterExtraction::RETURN[2]#33e91590
// yass: parameters@ParameterExtraction::RETURN[3]#4b9b621e
func TestGenerateAllowsUnambiguousSharedLines(t *testing.T) {
	tests := []struct {
		name string
		fn   string
		want []string
	}{
		{
			name: "one_field_several_names",
			fn: `func serve(
	a, b int, // @default 3 @desc "both"
) error {
	return nil
}`,
			want: []string{
				`{Name: "a", Type: "int", FlagName: "a", Default: "3", Desc: "both"},`,
				`{Name: "b", Type: "int", FlagName: "b", Default: "3", Desc: "both"},`,
			},
		},
		{
			name: "context_and_one_parameter",
			fn:   `func serve(ctx context.Context, port int) error { return nil } // @short p @default 8080`,
			want: []string{`{Name: "port", Type: "int", FlagName: "port", Short: "p", Default: "8080"},`},
		},
		{
			name: "comment_without_parameter_annotations",
			fn:   `func serve(host string, port int) error { return nil } // see @alice about @cmd`,
			want: []string{
				`{Name: "host", Type: "string", FlagName: "host"},`,
				`{Name: "port", Type: "int", FlagName: "port"},`,
			},
		},
		{
			name: "no_comment",
			fn:   `func serve(host string, port int) error { return nil }`,
			want: []string{
				`{Name: "host", Type: "string", FlagName: "host"},`,
				`{Name: "port", Type: "int", FlagName: "port"},`,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := generateSources(t, map[string]string{"main.go": sharedCommentHeader + tt.fn + "\n"})
			if err != nil {
				t.Fatalf("Generate: %v", err)
			}
			for _, want := range tt.want {
				if !strings.Contains(out, want) {
					t.Errorf("generated file lacks %s:\n%s", want, out)
				}
			}
		})
	}
}
