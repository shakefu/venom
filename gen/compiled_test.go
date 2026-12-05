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
