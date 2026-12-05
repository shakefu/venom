package gen

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// tempModule writes files into a fresh Go module example.com/mod that
// requires venom through a replace pointing at this checkout, runs Generate on
// each directory in genDirs (relative to the module root), and returns the
// module directory. The tests built on it compile and run real programs, so
// they prove the generated registrations against the Go runtime instead of
// against the generator's own idea of it.
func tempModule(t *testing.T, files map[string]string, genDirs ...string) string {
	t.Helper()
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on PATH")
	}

	venomDir, err := filepath.Abs("..")
	if err != nil {
		t.Fatalf("resolving the venom checkout: %v", err)
	}
	// Reuse venom's own requirements and checksums so the build resolves
	// entirely from the module cache the test run already populated.
	venomMod, err := os.ReadFile(filepath.Join(venomDir, "go.mod"))
	if err != nil {
		t.Fatalf("reading venom's go.mod: %v", err)
	}
	_, requirements, ok := strings.Cut(string(venomMod), "\n")
	if !ok || !strings.HasPrefix(string(venomMod), "module ") {
		t.Fatalf("venom's go.mod does not begin with its module line")
	}
	goMod := "module example.com/mod\n" + requirements +
		"\nrequire github.com/shakefu/venom v0.0.0\n" +
		"\nreplace github.com/shakefu/venom => " + venomDir + "\n"
	goSum, err := os.ReadFile(filepath.Join(venomDir, "go.sum"))
	if err != nil {
		t.Fatalf("reading venom's go.sum: %v", err)
	}

	dir := t.TempDir()
	write := func(name string, data []byte) {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("creating directory for %s: %v", name, err)
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatalf("writing %s: %v", name, err)
		}
	}
	write("go.mod", []byte(goMod))
	write("go.sum", goSum)
	for name, src := range files {
		write(name, []byte(src))
	}
	for _, genDir := range genDirs {
		if err := Generate(filepath.Join(dir, filepath.FromSlash(genDir))); err != nil {
			t.Fatalf("Generate(%s): %v", genDir, err)
		}
	}
	return dir
}

// goTest runs "go test" on the packages of the module in dir and returns its
// combined output and error.
func goTest(t *testing.T, dir string, packages ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("go", append([]string{"test", "-count=1"}, packages...)...)
	cmd.Dir = dir
	// -mod=mod lets go complete go.mod and go.sum for the replaced module;
	// GOPROXY=off makes a missing module fail at once instead of dialing out.
	cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod", "GOPROXY=off", "GOWORK=off")
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	return out.String(), err
}

// A "...string" @arg parameter is generated as the variadic []string argument
// and a compiled program dispatches to it with every remaining argument.
//
// yass: parameters@ParameterExtraction::RETURN[9]#e6d7d77f
// yass: registry@MetadataLookup::RETURN[3]#c9ead5ea
func TestCompiledVariadicParameter(t *testing.T) {
	dir := tempModule(t, map[string]string{
		"lib/lib.go": `package lib

import (
	"context"

	"github.com/shakefu/venom"
)

var got []string

func Cp(
	ctx context.Context,
	src string, // @arg @required
	rest ...string, // @arg
) error {
	got = append([]string{src}, rest...)
	return nil
}

func run(args ...string) error {
	root, _, err := venom.New(venom.WithName("lib")).Build(Cp)
	if err != nil {
		return err
	}
	root.SetArgs(args)
	return root.Execute()
}
`,
		"lib/lib_test.go": `package lib

import (
	"reflect"
	"testing"
)

func TestRun(t *testing.T) {
	if err := run("cp", "a", "b", "c"); err != nil {
		t.Fatal(err)
	}
	if want := []string{"a", "b", "c"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if err := run("cp", "a"); err != nil {
		t.Fatal(err)
	}
	if want := []string{"a"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
`,
	}, "lib")

	if out, err := goTest(t, dir, "./lib"); err != nil {
		t.Fatalf("go test failed: %v\n%s", err, out)
	}
}

// goRun runs "go run" for one package of the module in dir with args and
// returns its combined output and error.
func goRun(t *testing.T, dir, pkg string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("go", append([]string{"run", pkg}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod", "GOPROXY=off", "GOWORK=off")
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	return out.String(), err
}

// yass: generation@FunctionRegistration::RETURN[9]#e4fe75a3
func TestEscapeImportPath(t *testing.T) {
	for path, want := range map[string]string{
		"example.com/mod/cmd/app": "example.com/mod/cmd/app",
		"example.com/mod/pk.g":    "example.com/mod/pk%2eg",
		"gopkg.in/yaml.v3":        "gopkg.in/yaml%2ev3",
		"example.com":             "example%2ecom",
		"a/b c":                   "a/b%20c",
		"a/100%":                  "a/100%25",
		"a/caf\u00e9":             "a/caf%c3%a9",
	} {
		if got := escapeImportPath(path); got != want {
			t.Errorf("escapeImportPath(%q) = %q, want %q", path, got, want)
		}
	}
}

// A package whose directory name contains a dot is named with %2e by the Go
// runtime. The generated FullName must carry the same escaping, or the
// compiled package cannot find its own registration.
//
// yass: generation@FunctionRegistration::RETURN[9]#e4fe75a3
// yass: registry@MetadataLookup::RETURN[1]#f29bd3af
func TestCompiledDottedPackagePath(t *testing.T) {
	dir := tempModule(t, map[string]string{
		"pk.g/lib.go": `package pkg

import (
	"context"

	"github.com/shakefu/venom"
)

var Port int

func Serve(
	ctx context.Context,
	port int, // @default 8080
) error {
	Port = port
	return nil
}

func Version(ctx context.Context) error { return nil }

func Run(args ...string) error {
	root, _, err := venom.New(venom.WithName("pkg")).Build(Serve, Version)
	if err != nil {
		return err
	}
	root.SetArgs(args)
	return root.Execute()
}
`,
		"pk.g/lib_test.go": `package pkg

import "testing"

func TestRun(t *testing.T) {
	if err := Run("serve", "--port", "9"); err != nil {
		t.Fatal(err)
	}
	if Port != 9 {
		t.Fatalf("Port = %d, want 9", Port)
	}
}
`,
	}, "pk.g")

	generated, err := os.ReadFile(filepath.Join(dir, "pk.g", "venom_gen.go"))
	if err != nil {
		t.Fatal(err)
	}
	if want := `FullName:    "example.com/mod/pk%2eg.Serve",`; !strings.Contains(string(generated), want) {
		t.Errorf("generated file lacks %s:\n%s", want, generated)
	}
	if out, err := goTest(t, dir, "./pk.g"); err != nil {
		t.Fatalf("go test failed: %v\n%s", err, out)
	}
}

// A main package is registered under "main.", its name in the program. The
// test binary go test builds for it names the same functions by import path;
// a test there must still be able to Build its own commands, the program must
// keep working, and a function of another package must not borrow a "main."
// registration of the same name.
//
// yass: registry@MetadataLookup::RETURN[4]#10fe8d03
// yass: registry@MetadataLookup::INVARIANT[1]#82dd680d
// yass: registry@MetadataLookup::ERROR[3]#0276290f
func TestCompiledMainPackageUnderTest(t *testing.T) {
	dir := tempModule(t, map[string]string{
		"cmd/app/main.go": `package main

import (
	"context"
	"fmt"

	"github.com/shakefu/venom"
)

var gotPort int

func Serve(
	ctx context.Context,
	port int, // @short p @default 8080
) error {
	gotPort = port
	fmt.Println("serving on", port)
	return nil
}

func version(ctx context.Context) error { return nil }

func main() { venom.Execute(Serve, version) }
`,
		"cmd/app/main_test.go": `package main

import (
	"testing"

	"example.com/mod/other"
	"github.com/shakefu/venom"
)

func TestBuildOwnCommands(t *testing.T) {
	root, _, err := venom.New(venom.WithName("app")).Build(Serve, version)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	root.SetArgs([]string{"serve", "-p", "9"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if gotPort != 9 {
		t.Fatalf("gotPort = %d, want 9", gotPort)
	}
}

func TestOtherPackageDoesNotBorrowMain(t *testing.T) {
	_, _, err := venom.New(venom.WithName("app")).Build(other.Serve)
	want := "venom: no metadata registered for example.com/mod/other.Serve; did you run go generate?"
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %s", err, want)
	}
}
`,
		// Never generated for: other.Serve is unregistered, and shares its
		// name with main's Serve.
		"other/other.go": `package other

import "context"

func Serve(ctx context.Context, port int) error { return nil }
`,
	}, "cmd/app")

	generated, err := os.ReadFile(filepath.Join(dir, "cmd", "app", "venom_gen.go"))
	if err != nil {
		t.Fatal(err)
	}
	if got := registeredNames(string(generated)); len(got) != 2 || got[0] != "main.Serve" || got[1] != "main.version" {
		t.Errorf("registered %v, want main.Serve and main.version only", got)
	}

	if out, err := goTest(t, dir, "./cmd/app"); err != nil {
		t.Fatalf("go test failed: %v\n%s", err, out)
	}
	out, err := goRun(t, dir, "./cmd/app", "serve", "--port", "7")
	if err != nil {
		t.Fatalf("go run failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "serving on 7") {
		t.Errorf("go run output = %q, want it to serve on 7", out)
	}
}
