package gen

import (
	"go/parser"
	"strings"
	"testing"
)

// yass: parameters@ParameterExtraction::RETURN[9]#e6d7d77f
func TestRenderType(t *testing.T) {
	tests := []struct{ src, want string }{
		{"string", "string"},
		{"time.Duration", "time.Duration"},
		{"[]string", "[]string"},
		{"*venom.Setting[int]", "*venom.Setting[int]"},
		{"(int)", "int"},
		{"map[string]int", "map[string]int"},
		{"[4]byte", "[4]byte"},
		{"chan<- int", "chan<- int"},
		{"func(int) error", "func(int) error"},
		{"[]*pkg.Thing", "[]*pkg.Thing"},
	}
	for _, tt := range tests {
		expr, err := parser.ParseExpr(tt.src)
		if err != nil {
			t.Fatalf("parsing %q: %v", tt.src, err)
		}
		if got := renderType(expr); got != tt.want {
			t.Errorf("renderType(%s) = %q, want %q", tt.src, got, tt.want)
		}
	}
}

// A Go variadic parameter renders as a slice, so "...string" with @arg is the
// variadic positional argument instead of an unsupported "*ast.Ellipsis".
//
// yass: parameters@ParameterExtraction::RETURN[9]#e6d7d77f
// yass: parameters@ParameterExtraction::RETURN[6]#1fc90e71
func TestGenerateVariadicParameterIsSlice(t *testing.T) {
	out, err := generateSources(t, map[string]string{"main.go": `package main

import (
	"context"

	"github.com/shakefu/venom"
)

func cp(
	ctx context.Context,
	src string, // @arg @required
	rest ...string, // @arg @desc "more files"
) error {
	return nil
}

func main() { venom.Execute(cp) }
`})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	want := `{Name: "rest", Type: "[]string", Position: 1, Cardinality: venom.ArgVariadic, Desc: "more files"},`
	if !strings.Contains(out, want) {
		t.Errorf("generated file lacks %s:\n%s", want, out)
	}
	if strings.Contains(out, "ast.") {
		t.Errorf("generated file carries an AST node name:\n%s", out)
	}
}

// yass: parameters@ParameterExtraction::INPUT[3]#15f923f1
// yass: parameters@ParameterExtraction::ERROR[2]#096c3fcf
// yass: parameters@ParameterExtraction::ERROR[3]#0b91c9b4
// yass: parameters@ParameterExtraction::ERROR[4]#cf2db615
// yass: parameters@ParameterExtraction::ERROR[5]#79ce54f4
// yass: parameters@ParameterExtraction::ERROR[6]#d8b03917
func TestGenerateRejectsUnsupportedTypes(t *testing.T) {
	const flagHint = "; use string, int, int64, float64, bool, []string or time.Duration"
	const liveHint = "; use *venom.Setting[T] with T one of string, int, int64, float64, bool, []string or time.Duration"
	const argHint = "; use string, int, int64, float64, bool or time.Duration, or []string for the variadic argument"

	tests := []struct {
		name   string
		params string
		want   string
	}{
		{
			name:   "map_flag",
			params: "labels map[string]string, // @desc x",
			want:   `gen: main.serve: parameter "labels": unsupported type "map[string]string" for a flag` + flagHint,
		},
		{
			name:   "int_slice_flag",
			params: "ports []int,",
			want:   `gen: main.serve: parameter "ports": unsupported type "[]int" for a flag` + flagHint,
		},
		{
			name:   "variadic_int_flag",
			params: "ports ...int,",
			want:   `gen: main.serve: parameter "ports": unsupported type "[]int" for a flag` + flagHint,
		},
		{
			name:   "pointer_flag",
			params: "name *string,",
			want:   `gen: main.serve: parameter "name": unsupported type "*string" for a flag` + flagHint,
		},
		{
			name:   "named_type_flag",
			params: "level Level,",
			want:   `gen: main.serve: parameter "level": unsupported type "Level" for a flag` + flagHint,
		},
		{
			name:   "second_name_of_field",
			params: "a, b uint,",
			want:   `gen: main.serve: parameter "a": unsupported type "uint" for a flag` + flagHint,
		},
		{
			name:   "live_type_argument",
			params: "limit *venom.Setting[uint], // @default 3",
			want:   `gen: main.serve: parameter "limit": unsupported type "*venom.Setting[uint]" for a live parameter` + liveHint,
		},
		{
			name:   "int_slice_positional",
			params: "ids []int, // @arg",
			want:   `gen: main.serve: parameter "ids": unsupported type "[]int" for a positional argument` + argHint,
		},
		{
			name:   "map_positional",
			params: "kv map[string]string, // @arg",
			want:   `gen: main.serve: parameter "kv": unsupported type "map[string]string" for a positional argument` + argHint,
		},
		{
			name:   "first_failing_parameter_wins",
			params: "ok int,\n\tbad1 uint,\n\tbad2 map[string]string,",
			want:   `gen: main.serve: parameter "bad1": unsupported type "uint" for a flag` + flagHint,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := generateSources(t, map[string]string{"main.go": `package main

import (
	"context"

	"github.com/shakefu/venom"
)

type Level int

func serve(
	ctx context.Context,
	` + tt.params + `
) error {
	return nil
}

func main() { venom.Execute(serve) }
`})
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

// Every supported type still generates, in each role.
//
// yass: parameters@ParameterExtraction::INPUT[3]#15f923f1
// yass: parameters@ParameterExtraction::INVARIANT[2]#c062f3be
func TestGenerateAcceptsSupportedTypes(t *testing.T) {
	out, err := generateSources(t, map[string]string{"main.go": `package main

import (
	"context"
	"time"

	"github.com/shakefu/venom"
)

func flags(
	ctx context.Context,
	a string,
	b int,
	c int64,
	d float64,
	e bool,
	f []string,
	g time.Duration,
	h *venom.Setting[[]string],
	i *venom.Setting[time.Duration],
) error {
	return nil
}

func args(
	a string, // @arg
	b int, // @arg
	c int64, // @arg
	d float64, // @arg
	e bool, // @arg
	g time.Duration, // @arg
	f []string, // @arg
) error {
	return nil
}

func unnamed(context.Context, map[string]int) error { return nil }

func main() { venom.Execute(flags, args, unnamed) }
`})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	for _, want := range []string{
		`{Name: "f", Type: "[]string", FlagName: "f"},`,
		`{Name: "g", Type: "time.Duration", FlagName: "g"},`,
		`{Name: "h", Type: "[]string", FlagName: "h", Live: true},`,
		`{Name: "i", Type: "time.Duration", FlagName: "i", Live: true},`,
		`{Name: "g", Type: "time.Duration", Position: 5, Cardinality: venom.ArgOptional},`,
		`{Name: "f", Type: "[]string", Position: 6, Cardinality: venom.ArgVariadic},`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("generated file lacks %s:\n%s", want, out)
		}
	}
}
