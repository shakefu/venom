package gen

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// generateSources writes the named sources into a fresh directory, runs
// Generate on it, and returns the generated file ("" when none was written).
func generateSources(t *testing.T, sources map[string]string) (string, error) {
	t.Helper()
	dir := t.TempDir()
	for name, src := range sources {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0644); err != nil {
			t.Fatalf("writing %s: %v", name, err)
		}
	}
	genErr := GenerateWithWarnings(dir, io.Discard)
	out, err := os.ReadFile(filepath.Join(dir, "venom_gen.go"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("reading generated file: %v", err)
	}
	return string(out), genErr
}

var fullNameRE = regexp.MustCompile(`FullName:\s+"([^"]+)"`)

// registeredNames returns the FullName of every registration, in file order.
func registeredNames(generated string) []string {
	var names []string
	for _, m := range fullNameRE.FindAllStringSubmatch(generated, -1) {
		names = append(names, m[1])
	}
	return names
}

func TestParseAnnotations(t *testing.T) {
	tests := []struct {
		name    string
		comment string
		want    map[string]string
	}{
		{
			name:    "short and default and desc",
			comment: `// @short p @default 8080 @desc "port to listen on"`,
			want:    map[string]string{"short": "p", "default": "8080", "desc": "port to listen on"},
		},
		{
			name:    "default and desc bare",
			comment: `// @default localhost @desc "host to bind"`,
			want:    map[string]string{"default": "localhost", "desc": "host to bind"},
		},
		{
			name:    "required flag",
			comment: `// @required @desc "must provide this"`,
			want:    map[string]string{"required": "true", "desc": "must provide this"},
		},
		{
			name:    "cmd annotation",
			comment: `// @cmd starts the HTTP server`,
			want:    map[string]string{"cmd": "starts the HTTP server"},
		},
		{
			name:    "empty comment",
			comment: `//`,
			want:    map[string]string{},
		},
		{
			name:    "no annotations",
			comment: `// just a regular comment`,
			want:    map[string]string{},
		},
		{
			name:    "desc with dot default",
			comment: `// @default . @desc "directory to initialize"`,
			want:    map[string]string{"default": ".", "desc": "directory to initialize"},
		},
		{
			name:    "only required",
			comment: `// @required`,
			want:    map[string]string{"required": "true"},
		},
		{
			name:    "short only",
			comment: `// @short v`,
			want:    map[string]string{"short": "v"},
		},
		{
			name:    "arg annotation",
			comment: `// @arg @desc "file path"`,
			want:    map[string]string{"arg": "", "desc": "file path"},
		},
		{
			name:    "arg with required",
			comment: `// @arg @required @desc "input file"`,
			want:    map[string]string{"arg": "", "required": "true", "desc": "input file"},
		},
		{
			name:    "arg alone",
			comment: `// @arg`,
			want:    map[string]string{"arg": ""},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := parseAnnotations(tt.comment)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("parseAnnotations(%q)\n  got  %v\n  want %v", tt.comment, got, tt.want)
			}
		})
	}
}

func TestFuncNameToCommandPath(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want []string
	}{
		{"simple", "serve", []string{"serve"}},
		{"camelCase", "initProject", []string{"init-project"}},
		{"underscore", "serve_tls", []string{"serve", "tls"}},
		{"camelCase segments", "init_fastProject", []string{"init", "fast-project"}},
		{"multi underscore", "init_project_fast", []string{"init", "project", "fast"}},
		{"package prefix", "main.serve", []string{"serve"}},
		{"package prefix with underscore", "main.init_project", []string{"init", "project"}},
		{"leading underscore", "_hidden", []string{"hidden"}},
		{"only underscores", "___", nil},
		{"empty", "", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := funcNameToCommandPath(tt.in)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("funcNameToCommandPath(%q) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

func TestParamToFlagName(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{"port", "port"},
		{"serverPort", "server-port"},
		{"TLSConfig", "tls-config"},
		{"initProject", "init-project"},
		{"", ""},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got := paramToFlagName(tt.in)
			if got != tt.want {
				t.Errorf("paramToFlagName(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestGenerate(t *testing.T) {
	// Copy testdata/simple/input.go to a temp directory, run Generate, compare output.
	tmpDir := t.TempDir()

	input, err := os.ReadFile(filepath.Join("testdata", "simple", "input.go"))
	if err != nil {
		t.Fatalf("reading input: %v", err)
	}

	// Write the input file as main.go in the temp dir.
	if err := os.WriteFile(filepath.Join(tmpDir, "main.go"), input, 0644); err != nil {
		t.Fatalf("writing main.go: %v", err)
	}

	// Run the generator.
	if err := Generate(tmpDir); err != nil {
		t.Fatalf("Generate: %v", err)
	}

	// Read the generated file.
	got, err := os.ReadFile(filepath.Join(tmpDir, "venom_gen.go"))
	if err != nil {
		t.Fatalf("reading generated file: %v", err)
	}

	// Read the expected file.
	expected, err := os.ReadFile(filepath.Join("testdata", "simple", "expected_gen.go"))
	if err != nil {
		t.Fatalf("reading expected file: %v", err)
	}

	// Normalize line endings and trailing whitespace for comparison.
	gotStr := strings.TrimSpace(string(got))
	expectedStr := strings.TrimSpace(string(expected))

	if gotStr != expectedStr {
		t.Errorf("generated output does not match expected.\n--- GOT ---\n%s\n--- EXPECTED ---\n%s", gotStr, expectedStr)
	}
}

// TestGenerateRelativeDirKeepsSubpackagePath verifies
// generation@QualifiedNameDerivation: a relative input directory below the
// module root still yields the subpackage import path in FullName.
func TestGenerateRelativeDirKeepsSubpackagePath(t *testing.T) {
	modDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(modDir, "go.mod"), []byte("module example.com/mod\n"), 0644); err != nil {
		t.Fatalf("writing go.mod: %v", err)
	}
	subDir := filepath.Join(modDir, "sub")
	if err := os.Mkdir(subDir, 0755); err != nil {
		t.Fatalf("creating subpackage: %v", err)
	}
	src := "package sub\n\nimport \"github.com/shakefu/venom\"\n\nfunc serve() {}\n\nfunc Run() { venom.Execute(serve) }\n"
	if err := os.WriteFile(filepath.Join(subDir, "sub.go"), []byte(src), 0644); err != nil {
		t.Fatalf("writing sub.go: %v", err)
	}

	t.Chdir(subDir)
	if err := Generate("."); err != nil {
		t.Fatalf("Generate: %v", err)
	}

	got, err := os.ReadFile("venom_gen.go")
	if err != nil {
		t.Fatalf("reading generated file: %v", err)
	}
	if want := `"example.com/mod/sub.serve"`; !strings.Contains(string(got), want) {
		t.Errorf("generated file missing FullName %s:\n%s", want, got)
	}
}

// TestParseModulePath verifies generation@QualifiedNameDerivation: the module
// directive is parsed as go.mod syntax rather than taken as raw line text.
func TestParseModulePath(t *testing.T) {
	tests := []struct {
		name  string
		gomod string
		want  string
	}{
		{"bare", "module example.com/q\n\ngo 1.26\n", "example.com/q"},
		{"trailing comment", "module example.com/q // the module\n", "example.com/q"},
		{"comment without space", "module example.com/q//x\n", "example.com/q"},
		{"quoted with comment", "module \"example.com/q\" // comment\n", "example.com/q"},
		{"backquoted", "module `example.com/q`\n", "example.com/q"},
		{"tab separated", "module\texample.com/q\n", "example.com/q"},
		{"quote without space", "module\"example.com/q\"\n", "example.com/q"},
		{"leading comments and CRLF", "// header\r\n\r\nmodule example.com/q\r\n", "example.com/q"},
		{"comment mentioning module", "// module moved\nmodule example.com/q\n", "example.com/q"},
		{"block form", "module (\n\t// comment\n\n\texample.com/q // trailing\n)\n", "example.com/q"},
		{"quoted block form", "module ( // open\n\t\"example.com/q\"\n)\n", "example.com/q"},
		{"empty block", "module (\n)\n", ""},
		{"no directive", "go 1.26\n\nrequire example.com/module v1.0.0\n", ""},
		{"similar keyword", "modules example.com/q\n", ""},
		{"empty directive", "module // nothing\n", ""},
		{"unterminated quote", "module \"example.com/q\n", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := parseModulePath([]byte(tt.gomod)); got != tt.want {
				t.Errorf("parseModulePath(%q) = %q, want %q", tt.gomod, got, tt.want)
			}
		})
	}
}

// TestGenerateQuotedModuleDirective verifies
// generation@QualifiedNameDerivation end to end: quotes and a trailing comment
// on the module directive do not leak into FullName.
func TestGenerateQuotedModuleDirective(t *testing.T) {
	modDir := t.TempDir()
	gomod := "module \"example.com/q\" // comment\n\ngo 1.26\n"
	if err := os.WriteFile(filepath.Join(modDir, "go.mod"), []byte(gomod), 0644); err != nil {
		t.Fatalf("writing go.mod: %v", err)
	}
	subDir := filepath.Join(modDir, "sub")
	if err := os.Mkdir(subDir, 0755); err != nil {
		t.Fatalf("creating subpackage: %v", err)
	}
	src := "package sub\n\nimport \"github.com/shakefu/venom\"\n\nfunc serve() {}\n\nfunc Run() { venom.Execute(serve) }\n"
	if err := os.WriteFile(filepath.Join(subDir, "sub.go"), []byte(src), 0644); err != nil {
		t.Fatalf("writing sub.go: %v", err)
	}
	if err := Generate(subDir); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(subDir, "venom_gen.go"))
	if err != nil {
		t.Fatalf("reading generated file: %v", err)
	}
	if names, want := registeredNames(string(got)), []string{"example.com/q/sub.serve"}; !reflect.DeepEqual(names, want) {
		t.Errorf("registered %v, want %v", names, want)
	}
}

// TestGenerateLiveParams: a *venom.Setting[T] parameter, under the plain or
// an aliased venom import, becomes flag metadata with Type T and Live true.
//
// yass: parameters@ParameterExtraction::RETURN[7]#c794ba93
// yass: parameters@ParameterExtraction::RETURN[8]#4357bcb0
// yass: generation@FunctionRegistration::RETURN[8]#7ef16981
func TestGenerateLiveParams(t *testing.T) {
	out, err := generateSources(t, map[string]string{
		"main.go": `package main

import (
	"context"
	"time"

	"github.com/shakefu/venom"
)

// @cmd serve
func serve(
	ctx context.Context,
	workers *venom.Setting[int], // @default 16 @desc "workers"
	tags *(venom.Setting[[]string]), // @secret
) error {
	return nil
}

func main() { venom.Execute(serve, watch) }
`,
		"watch.go": `package main

import (
	"context"
	"time"

	v "github.com/shakefu/venom"
)

// @cmd watch
func watch(ctx context.Context, ttl *v.Setting[time.Duration]) error { return nil } // @default 1m
`,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`{Name: "workers", Type: "int", FlagName: "workers", Default: "16", Desc: "workers", Live: true}`,
		`{Name: "tags", Type: "[]string", FlagName: "tags", Live: true, Secret: true}`,
		`{Name: "ttl", Type: "time.Duration", FlagName: "ttl", Default: "1m", Live: true}`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("generated file lacks %s:\n%s", want, out)
		}
	}
}

// TestGenerateLocalSettingIsNotLive: a Setting type declared in the package is
// not venom's, so the parameter is an ordinary one of an unsupported type.
//
// yass: parameters@ParameterExtraction::RETURN[8]#4357bcb0
// yass: parameters@ParameterExtraction::ERROR[3]#0b91c9b4
func TestGenerateLocalSettingIsNotLive(t *testing.T) {
	_, err := generateSources(t, map[string]string{"main.go": `package main

import "github.com/shakefu/venom"

type Setting[T any] struct{ v T }

func serve(
	local *Setting[int], // @desc "not venom's"
) error {
	return nil
}

func main() { venom.Execute(serve) }
`})
	want := `gen: main.serve: parameter "local": unsupported type "*Setting[int]" for a flag; use string, int, int64, float64, bool, []string or time.Duration`
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %s", err, want)
	}
}

// TestGenerateLiveParamArgRejected: @arg on a live parameter is an error and
// no file is written.
//
// yass: parameters@ParameterExtraction::ERROR[1]#919e33e9
// yass: parameters@ParameterExtraction::ERROR[2]#096c3fcf
func TestGenerateLiveParamArgRejected(t *testing.T) {
	out, err := generateSources(t, map[string]string{"main.go": `package main

import (
	"context"

	"github.com/shakefu/venom"
)

func serve(
	ctx context.Context,
	workers *venom.Setting[int], // @arg
) error {
	return nil
}

func main() { venom.Execute(serve) }
`})
	want := `gen: main.serve: parameter "workers": a live parameter cannot be a positional argument`
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %s", err, want)
	}
	if out != "" {
		t.Errorf("a generated file was written:\n%s", out)
	}
}

// TestParseAnnotationsSecret: @secret takes no value, like @required.
//
// yass: generation@AnnotationParsing::RETURN[1]#04ab9009
// yass: parameters@ParameterExtraction::INPUT[2]#b2ceebdd
func TestParseAnnotationsSecret(t *testing.T) {
	for comment, want := range map[string]map[string]string{
		`// @secret @desc "api token"`: {"secret": "true", "desc": "api token"},
		`// @secret api token`:         {"secret": "true"},
		`// @desc token @secret`:       {"desc": "token", "secret": "true"},
	} {
		if got := parseAnnotations(comment); !reflect.DeepEqual(got, want) {
			t.Errorf("parseAnnotations(%q) = %v, want %v", comment, got, want)
		}
	}
}
