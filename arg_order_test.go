package venom

import (
	"context"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

// A function whose positional argument is declared before and between its
// flags receives every value at its own place in the signature.
//
// yass: runtime@CommandInvocation::RETURN[1]#24a8f614
func TestDispatchFollowsSignatureOrder(t *testing.T) {
	var gotName, gotGreeting, gotTarget string
	var gotLoud bool
	fn := func(ctx context.Context, name string, loud bool, target string, greeting string) error {
		gotName, gotLoud, gotTarget, gotGreeting = name, loud, target, greeting
		return nil
	}
	meta := &FuncMeta{
		FullName:    "test.greet",
		CommandPath: []string{"greet"},
		Params: []ParamMeta{
			{Name: "loud", Type: "bool", FlagName: "loud", Index: 2},
			{Name: "greeting", Type: "string", FlagName: "greeting", Index: 4},
		},
		PositionalArgs: []PositionalArgMeta{
			{Name: "name", Type: "string", Position: 0, Cardinality: ArgRequired, Index: 1},
			{Name: "target", Type: "string", Position: 1, Cardinality: ArgOptional, Default: "world", Index: 3},
		},
		Func: fn,
	}
	Register(meta)

	v := viper.New()
	v.Set("loud", true)
	v.Set("greeting", "hello")
	cmd := buildCommand(meta, v, nil)
	cmd.SetContext(context.Background())
	if err := cmd.RunE(cmd, []string{"alice"}); err != nil {
		t.Fatalf("RunE: %v", err)
	}
	if gotName != "alice" || !gotLoud || gotTarget != "world" || gotGreeting != "hello" {
		t.Errorf("got name=%q loud=%v target=%q greeting=%q, want alice true world hello",
			gotName, gotLoud, gotTarget, gotGreeting)
	}
}

// Metadata that records no Index, as generated before the field existed,
// still passes the flag values before the positional values.
//
// yass: runtime@CommandInvocation::RETURN[1]#24a8f614
func TestDispatchWithoutIndexPassesFlagsFirst(t *testing.T) {
	var gotVerbose bool
	var gotSrc string
	fn := func(ctx context.Context, verbose bool, src string) error {
		gotVerbose, gotSrc = verbose, src
		return nil
	}
	meta := &FuncMeta{
		FullName:       "test.legacy",
		CommandPath:    []string{"legacy"},
		Params:         []ParamMeta{{Name: "verbose", Type: "bool", FlagName: "verbose"}},
		PositionalArgs: []PositionalArgMeta{{Name: "src", Type: "string", Position: 0, Cardinality: ArgRequired}},
		Func:           fn,
	}
	Register(meta)

	v := viper.New()
	v.Set("verbose", true)
	cmd := buildCommand(meta, v, nil)
	cmd.SetContext(context.Background())
	if err := cmd.RunE(cmd, []string{"a.txt"}); err != nil {
		t.Fatalf("RunE: %v", err)
	}
	if !gotVerbose || gotSrc != "a.txt" {
		t.Errorf("got verbose=%v src=%q, want true a.txt", gotVerbose, gotSrc)
	}
}

// Register accepts Index values that are all zero or number the parameters
// from 1, and panics with the bad_index message for anything else.
//
// yass: registry@Register::INPUT[3]#f1feacb2
// yass: registry@Register::ERROR[2]#048baa39
func TestRegisterIndexValidation(t *testing.T) {
	build := func(flag, arg1, arg2 int) *FuncMeta {
		return &FuncMeta{
			FullName: "test.indexes",
			Params:   []ParamMeta{{Name: "v", Type: "bool", FlagName: "v", Index: flag}},
			PositionalArgs: []PositionalArgMeta{
				{Name: "a", Type: "string", Position: 0, Cardinality: ArgRequired, Index: arg1},
				{Name: "b", Type: "string", Position: 1, Cardinality: ArgOptional, Index: arg2},
			},
		}
	}
	tests := []struct {
		name             string
		flag, arg1, arg2 int
		wantPanic        bool
	}{
		{"all zero", 0, 0, 0, false},
		{"signature order", 2, 1, 3, false},
		{"partly recorded", 0, 1, 2, true},
		{"duplicate", 1, 1, 2, true},
		{"gap", 1, 2, 4, true},
		{"negative", -1, 1, 2, true},
		{"negative beside the first and last", -1, 1, 3, true},
		{"above the count", 1, 2, 5, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var msg string
			func() {
				defer func() {
					if r := recover(); r != nil {
						msg, _ = r.(string)
					}
				}()
				Register(build(tt.flag, tt.arg1, tt.arg2))
			}()
			if tt.wantPanic {
				want := "venom: test.indexes: parameter Index values must all be zero or number the 3 parameters from 1, each once, got ["
				if !strings.HasPrefix(msg, want) {
					t.Errorf("panic = %q, want prefix %q", msg, want)
				}
			} else if msg != "" {
				t.Errorf("unexpected panic: %s", msg)
			}
		})
	}
}
