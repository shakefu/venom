package gen

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// generateWarnings writes the sources into a fresh directory, runs
// GenerateWithWarnings and returns the warning lines with the directory
// prefix removed, plus the generated file ("" when none was written).
func generateWarnings(t *testing.T, sources map[string]string) (warnings []string, generated string, err error) {
	t.Helper()
	dir := t.TempDir()
	for name, src := range sources {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatalf("writing %s: %v", name, err)
		}
	}
	var buf bytes.Buffer
	err = GenerateWithWarnings(dir, &buf)
	out, readErr := os.ReadFile(filepath.Join(dir, "venom_gen.go"))
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		t.Fatalf("reading generated file: %v", readErr)
	}
	text := buf.String()
	if text != "" && !strings.HasSuffix(text, "\n") {
		t.Errorf("warnings do not end in a newline: %q", text)
	}
	for _, line := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
		if line != "" {
			warnings = append(warnings, strings.TrimPrefix(line, dir+string(filepath.Separator)))
		}
	}
	return warnings, string(out), err
}

const skippedSuffix = " was not recognised as a venom app call, so its functions were not registered"

// Every call shape discovery cannot follow is reported, once, with its file,
// line and text, and registers nothing.
//
// yass: generation@GenerateWithWarnings::INPUT[1]#37b6aa8f
// yass: generation@GenerateWithWarnings::SIDE-EFFECT[1]#4980f085
// yass: generation@Generate::INVARIANT[1]#6dce66ab
func TestGenerateWarnsOnSkippedCalls(t *testing.T) {
	warnings, generated, err := generateWarnings(t, map[string]string{
		"a_main.go": `package main

import (
	"context"

	"github.com/shakefu/venom"
)

type server struct{ app *venom.App }

func (s *server) App() *venom.App { return s.app }

type myApp = venom.App

func wrap() *myApp { return venom.New() }

func serve(ctx context.Context) error { return nil }

func version(ctx context.Context) error { return nil }

func main() {
	s := &server{app: venom.New()}
	s.app.Execute(serve, version)
	s.App().Build(serve)
	wrap().Execute(
		version,
	)
	apps := []*venom.App{venom.New()}
	apps[0].Execute(serve)
	venom.Execute(serve)
}
`,
		"b_dot.go": `package main

import . "github.com/shakefu/venom"

func dot() {
	app := New()
	app.Execute(version)
}
`,
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	want := []string{
		"a_main.go:23: warning: s.app.Execute(serve, version)" + skippedSuffix,
		"a_main.go:24: warning: s.App().Build(serve)" + skippedSuffix,
		"a_main.go:25: warning: wrap().Execute(version)" + skippedSuffix,
		"a_main.go:29: warning: apps[0].Execute(serve)" + skippedSuffix,
		"b_dot.go:7: warning: app.Execute(version)" + skippedSuffix,
	}
	if strings.Join(warnings, "\n") != strings.Join(want, "\n") {
		t.Errorf("warnings\n  got:\n%s\n  want:\n%s", strings.Join(warnings, "\n"), strings.Join(want, "\n"))
	}
	if got := registeredNames(generated); len(got) != 1 || got[0] != "main.serve" {
		t.Errorf("registered %v, want only main.serve from the accepted call", got)
	}
}

// A package whose only calls are skipped writes no file and returns nil, but
// still says why.
//
// yass: generation@Generate::SIDE-EFFECT[6]#2e975c9e
// yass: generation@Generate::RETURN[2]#828199a4
func TestGenerateWarnsWhenNothingIsDiscovered(t *testing.T) {
	warnings, generated, err := generateWarnings(t, map[string]string{"main.go": `package main

import "github.com/shakefu/venom"

type server struct{ app *venom.App }

func serve() {}

func main() {
	s := server{app: venom.New()}
	s.app.Execute(serve)
}
`})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if generated != "" {
		t.Errorf("a generated file was written:\n%s", generated)
	}
	want := "main.go:11: warning: s.app.Execute(serve)" + skippedSuffix
	if len(warnings) != 1 || warnings[0] != want {
		t.Errorf("warnings = %q, want one line %q", warnings, want)
	}
}

// Calls that merely share the name stay quiet: no venom import in the file,
// no package function among the arguments, or an accepted call.
//
// yass: generation@GenerateWithWarnings::SIDE-EFFECT[1]#4980f085
func TestGenerateDoesNotWarnOnUnrelatedCalls(t *testing.T) {
	warnings, generated, err := generateWarnings(t, map[string]string{
		"main.go": `package main

import (
	"context"
	"io"
	"text/template"

	"github.com/charmbracelet/fang"
	"github.com/shakefu/venom"
	"github.com/spf13/cobra"
)

func serve(ctx context.Context) error { return nil }

func render(tmpl *template.Template, w io.Writer, data any) error {
	return tmpl.Execute(w, data)
}

func run(ctx context.Context, root *cobra.Command, serve string) error {
	if err := root.Execute(); err != nil {
		return err
	}
	_ = builder.Build(serve)
	return fang.Execute(ctx, root)
}

func main() {
	app := venom.New()
	app.Execute(serve)
	venom.New().Build(serve)
}
`,
		"other.go": `package main

type runner struct{}

func (runner) Execute(fns ...any) {}

func (runner) Build(fns ...any) error { return nil }

var builder runner

func other() {
	var r runner
	r.Execute(serve)
}
`,
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if len(warnings) != 0 {
		t.Errorf("unexpected warnings:\n%s", strings.Join(warnings, "\n"))
	}
	if got := registeredNames(generated); len(got) != 2 {
		t.Errorf("registered %v, want main.serve twice", got)
	}
}

// Warnings are written before extraction, so they survive an extraction
// error, and a nil writer discards them.
//
// yass: generation@Generate::SIDE-EFFECT[6]#2e975c9e
// yass: generation@GenerateWithWarnings::INPUT[2]#7d734daf
func TestGenerateWarningsAndErrors(t *testing.T) {
	sources := map[string]string{"main.go": `package main

import "github.com/shakefu/venom"

type server struct{ app *venom.App }

func serve(labels map[string]string) {}

func main() {
	s := server{app: venom.New()}
	s.app.Execute(serve)
	venom.Execute(serve)
}
`}
	warnings, _, err := generateWarnings(t, sources)
	if err == nil || !strings.Contains(err.Error(), `unsupported type "map[string]string"`) {
		t.Fatalf("err = %v, want the unsupported type error", err)
	}
	if len(warnings) != 1 || !strings.HasPrefix(warnings[0], "main.go:11: warning: s.app.Execute(serve)") {
		t.Errorf("warnings = %q, want the skipped call", warnings)
	}

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(sources["main.go"]), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := GenerateWithWarnings(dir, nil); err == nil {
		t.Error("GenerateWithWarnings(dir, nil) succeeded, want the same error")
	}
}

type failingWriter struct{ calls int }

func (w *failingWriter) Write(p []byte) (int, error) {
	w.calls++
	return 0, errors.New("warning writer is broken")
}

const skippedAndAccepted = `package main

import "github.com/shakefu/venom"

type server struct{ app *venom.App }

func serve() {}

func main() {
	s := server{app: venom.New()}
	s.app.Execute(serve)
	venom.Execute(serve)
}
`

// A writer that fails costs the warning, never the generation.
//
// yass: generation@GenerateWithWarnings::ERROR[1]#e212dd8c
// yass: generation@GenerateWithWarnings::RETURN[1]#baa27e03
func TestGenerateIgnoresWarningWriterErrors(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(skippedAndAccepted), 0o644); err != nil {
		t.Fatal(err)
	}
	w := &failingWriter{}
	if err := GenerateWithWarnings(dir, w); err != nil {
		t.Fatalf("GenerateWithWarnings: %v", err)
	}
	if w.calls == 0 {
		t.Error("the warning was never written")
	}
	out, err := os.ReadFile(filepath.Join(dir, "venom_gen.go"))
	if err != nil {
		t.Fatalf("reading generated file: %v", err)
	}
	if got := registeredNames(string(out)); len(got) != 1 || got[0] != "main.serve" {
		t.Errorf("registered %v, want main.serve", got)
	}
}

// captureStderr runs fn with os.Stderr redirected and returns what it wrote.
func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	saved := os.Stderr
	os.Stderr = w
	defer func() { os.Stderr = saved }()
	fn()
	w.Close()
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(r); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

// Generate reports skipped calls on the process's standard error;
// GenerateWithWarnings writes only to its writer.
//
// yass: generation@Generate::SIDE-EFFECT[5]#07544bee
// yass: generation@GenerateWithWarnings::SIDE-EFFECT[2]#83756534
func TestGenerateWarningDestination(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(skippedAndAccepted), 0o644); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(dir, "main.go") + ":11: warning: s.app.Execute(serve)" + skippedSuffix + "\n"

	got := captureStderr(t, func() {
		if err := Generate(dir); err != nil {
			t.Errorf("Generate: %v", err)
		}
	})
	if got != want {
		t.Errorf("Generate wrote to stderr\n  got  %q\n  want %q", got, want)
	}

	var buf bytes.Buffer
	got = captureStderr(t, func() {
		if err := GenerateWithWarnings(dir, &buf); err != nil {
			t.Errorf("GenerateWithWarnings: %v", err)
		}
	})
	if got != "" {
		t.Errorf("GenerateWithWarnings wrote to stderr: %q", got)
	}
	if buf.String() != want {
		t.Errorf("GenerateWithWarnings wrote\n  got  %q\n  want %q", buf.String(), want)
	}
}
