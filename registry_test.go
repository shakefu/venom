package venom

import (
	"context"
	"reflect"
	"strings"
	"testing"
)

var variadicGot []string

func variadicCommand(ctx context.Context, first string, rest ...string) error {
	variadicGot = append([]string{first}, rest...)
	return nil
}

func plainCommand(ctx context.Context) error { return nil }

// A variadic command function is dispatched with its "...string" parameter
// passed as the one []string the metadata declares.
//
// yass: registry@MetadataLookup::RETURN[3]#c9ead5ea
// yass: registry@MetadataLookup::INVARIANT[1]#b5926d1e
func TestLookupMetaVariadicFunction(t *testing.T) {
	Register(&FuncMeta{
		FullName:    funcName(variadicCommand),
		CommandPath: []string{"variadic"},
		PositionalArgs: []PositionalArgMeta{
			{Name: "first", Type: "string", Position: 0, Cardinality: ArgRequired},
			{Name: "rest", Type: "[]string", Position: 1, Cardinality: ArgVariadic},
		},
	})

	for _, tt := range []struct {
		args []string
		want []string
	}{
		{[]string{"variadic", "a", "b", "c"}, []string{"a", "b", "c"}},
		{[]string{"variadic", "a"}, []string{"a"}},
	} {
		root, _, err := New(WithName("app")).Build(variadicCommand)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		root.SetArgs(tt.args)
		variadicGot = nil
		if err := root.Execute(); err != nil {
			t.Fatalf("Execute(%v): %v", tt.args, err)
		}
		if !reflect.DeepEqual(variadicGot, tt.want) {
			t.Errorf("Execute(%v) passed %v, want %v", tt.args, variadicGot, tt.want)
		}
	}
}

// yass: registry@MetadataLookup::RETURN[1]#e1bc6b43
// yass: registry@MetadataLookup::RETURN[2]#24088f73
func TestLookupMetaKeepsPlainFunction(t *testing.T) {
	Register(&FuncMeta{FullName: funcName(plainCommand), CommandPath: []string{"plain"}})
	meta, err := lookupMeta(plainCommand)
	if err != nil {
		t.Fatalf("lookupMeta: %v", err)
	}
	if reflect.ValueOf(meta.Func).Pointer() != reflect.ValueOf(plainCommand).Pointer() {
		t.Error("Func is not the supplied function")
	}
}

func unregisteredCommand(ctx context.Context) error { return nil }

// yass: registry@MetadataLookup::ERROR[3]#ff846a35
func TestLookupMetaUnregistered(t *testing.T) {
	_, err := lookupMeta(unregisteredCommand)
	want := "venom: no metadata registered for github.com/shakefu/venom.unregisteredCommand; did you run go generate?"
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %s", err, want)
	}
	if !strings.HasSuffix(funcName(unregisteredCommand), ".unregisteredCommand") {
		t.Errorf("funcName = %q", funcName(unregisteredCommand))
	}
}
