package gen

import (
	"strings"
	"testing"
)

// A function with an @arg parameter declared before a flag records every
// parameter's place in the signature; a function whose flags all come first
// records none, so its generated source is unchanged.
//
// yass: parameters@ParameterExtraction::RETURN[10]#354f1889
// yass: parameters@ParameterExtraction::RETURN[11]#e3a695aa
func TestGenerateRecordsSignatureOrder(t *testing.T) {
	out, err := generateSources(t, map[string]string{
		"main.go": `package main

import (
	"context"

	"github.com/shakefu/venom"
)

func greet(
	ctx context.Context,
	name string, // @arg @required
	loud bool,
	target string, // @arg
	greeting string, // @default hello
) error {
	return nil
}

func flagsFirst(
	ctx context.Context,
	verbose bool,
	src string, // @arg @required
) error {
	return nil
}

func flagsOnly(ctx context.Context, verbose bool) error { return nil }

func main() { venom.Execute(greet, flagsFirst, flagsOnly) }
`,
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	for _, want := range []string{
		`{Name: "loud", Type: "bool", FlagName: "loud", Index: 2}`,
		`{Name: "greeting", Type: "string", FlagName: "greeting", Default: "hello", Index: 4}`,
		`{Name: "name", Type: "string", Position: 0, Cardinality: venom.ArgRequired, Index: 1}`,
		`{Name: "target", Type: "string", Position: 1, Cardinality: venom.ArgOptional, Index: 3}`,
		`{Name: "verbose", Type: "bool", FlagName: "verbose"}`,
		`{Name: "src", Type: "string", Position: 0, Cardinality: venom.ArgRequired}`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("generated source lacks %s\n%s", want, out)
		}
	}
	if n := strings.Count(out, "Index:"); n != 4 {
		t.Errorf("generated source sets Index %d times, want 4\n%s", n, out)
	}
}
