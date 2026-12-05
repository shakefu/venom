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
// yass: registry@MetadataLookup::INVARIANT[2]#b5926d1e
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

// yass: registry@MetadataLookup::RETURN[1]#f29bd3af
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

// yass: registry@MetadataLookup::ERROR[3]#0276290f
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

func fallbackCommand(ctx context.Context) error { return nil }

// This test binary is built for package github.com/shakefu/venom, so a
// function of that package registered the way the generator registers a main
// package's function, under "main.", resolves through the fallback.
//
// yass: registry@MetadataLookup::RETURN[4]#10fe8d03
func TestLookupMetaMainPackageFallback(t *testing.T) {
	if got := funcName(fallbackCommand); got != "github.com/shakefu/venom.fallbackCommand" {
		t.Fatalf("funcName = %q", got)
	}
	want := &FuncMeta{FullName: "main.fallbackCommand", CommandPath: []string{"fallback"}}
	Register(want)

	meta, err := lookupMeta(fallbackCommand)
	if err != nil {
		t.Fatalf("lookupMeta: %v", err)
	}
	if meta != want {
		t.Errorf("lookupMeta returned %+v, want the main.fallbackCommand registration", meta)
	}
}

// yass: registry@MetadataLookup::RETURN[4]#10fe8d03
// yass: registry@MetadataLookup::INVARIANT[1]#82dd680d
func TestMainPackageName(t *testing.T) {
	tests := []struct {
		name, binaryPkg string
		want            string
		ok              bool
	}{
		{"example.com/mod/cmd/app.serve", "example.com/mod/cmd/app", "main.serve", true},
		{"example.com/mod/cmd/app.serve.func1", "example.com/mod/cmd/app", "main.serve.func1", true},
		{"example.com/mod/cmd/my%2eapp.serve", "example.com/mod/cmd/my.app", "main.serve", true},
		{"command-line-arguments.serve", "command-line-arguments", "main.serve", true},
		// A function of another package never resolves to a main registration.
		{"example.com/mod/other.serve", "example.com/mod/cmd/app", "", false},
		{"example.com/mod/cmd/app/sub.serve", "example.com/mod/cmd/app", "", false},
		{"example.com/mod/cmd/application.serve", "example.com/mod/cmd/app", "", false},
		{"example.com/mod/cmd/app_test.serve", "example.com/mod/cmd/app", "", false},
		// An ordinary program: main's functions are already "main.".
		{"main.serve", "example.com/mod/cmd/app", "", false},
		// The path go records for the test binary of a package that is not main.
		{"example.com/mod/lib.serve", "example.com/mod/lib.test", "main.serve", true},
		{"example.com/mod/other.serve", "example.com/mod/lib.test", "", false},
		// No build information.
		{"example.com/mod/cmd/app.serve", "", "", false},
	}
	for _, tt := range tests {
		got, ok := mainPackageName(tt.name, tt.binaryPkg)
		if got != tt.want || ok != tt.ok {
			t.Errorf("mainPackageName(%q, %q) = %q, %v; want %q, %v", tt.name, tt.binaryPkg, got, ok, tt.want, tt.ok)
		}
	}
}

// yass: registry@MetadataLookup::RETURN[1]#f29bd3af
func TestEscapeImportPath(t *testing.T) {
	for path, want := range map[string]string{
		"example.com/mod/cmd/app": "example.com/mod/cmd/app",
		"example.com/mod/pk.g":    "example.com/mod/pk%2eg",
		"gopkg.in/yaml.v3":        "gopkg.in/yaml%2ev3",
		"example.com":             "example%2ecom",
		"main":                    "main",
		"a/b c":                   "a/b%20c",
		"a/100%":                  "a/100%25",
		"a/caf\u00e9":             "a/caf%c3%a9",
	} {
		if got := escapeImportPath(path); got != want {
			t.Errorf("escapeImportPath(%q) = %q, want %q", path, got, want)
		}
	}
}
