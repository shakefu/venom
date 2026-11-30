package gen

import (
	"reflect"
	"strings"
	"testing"
)

// commandFuncs is shared source for the discovery tests.
const commandFuncs = `
func serve(ctx context.Context, port int) error { return nil }

func initProject(ctx context.Context) error { return nil }
`

// TestGenerateIgnoresNonVenomCalls verifies generation@SourceDiscovery: only
// Execute and Build calls on the venom package or on a venom App are
// harvested, so the README "Owning execution" recipe generates and unrelated
// Execute/Build calls contribute nothing.
func TestGenerateIgnoresNonVenomCalls(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want []string
	}{
		{
			name: "README owning execution recipe",
			src: `package main

import (
	"context"
	"log"

	"github.com/charmbracelet/fang"
	"github.com/shakefu/venom"
)
` + commandFuncs + `
func run(ctx context.Context, opts ...venom.Option) error {
	app := venom.New(opts...)
	root, v, err := app.Build(serve, initProject)
	if err != nil {
		log.Fatal(err)
	}
	_ = v
	// Compose, mutate, dispatch yourself.
	return fang.Execute(ctx, root, fang.WithVersion("custom"))
}
`,
			want: []string{"main.serve", "main.initProject"},
		},
		{
			name: "Build then fang.Execute with discarded results",
			src: `package main

import (
	"context"

	"github.com/charmbracelet/fang"
	"github.com/shakefu/venom"
)
` + commandFuncs + `
func main() {
	ctx := context.Background()
	app := venom.New()
	root, _, _ := app.Build(serve)
	fang.Execute(ctx, root, fang.WithVersion("x"))
}
`,
			want: []string{"main.serve"},
		},
		{
			name: "template Execute naming a declared function",
			src: `package main

import (
	"context"
	"io"
	"text/template"

	"github.com/shakefu/venom"
)
` + commandFuncs + `
func data() {}

func w() {}

func render(tmpl *template.Template, w io.Writer, data any) error {
	return tmpl.Execute(w, data)
}

func main() {
	venom.Execute(serve)
}
`,
			want: []string{"main.serve"},
		},
		{
			name: "renamed import",
			src: `package main

import (
	"context"

	vnm "github.com/shakefu/venom"
)
` + commandFuncs + `
func main() {
	app := vnm.New()
	app.Execute(serve)
	vnm.Execute(initProject)
}
`,
			want: []string{"main.serve", "main.initProject"},
		},
		{
			name: "venom identifier that is not the venom package",
			src: `package main

import "context"
` + commandFuncs + `
type runner struct{}

func (runner) Execute(fns ...any) {}

func main() {
	venom := runner{}
	venom.Execute(serve)
}
`,
			want: nil,
		},
		{
			name: "local variable shadowing the venom import",
			src: `package main

import (
	"context"

	"github.com/shakefu/venom"
)
` + commandFuncs + `
type runner struct{}

func (runner) Execute(fns ...any) {}

func main() {
	venom.Execute(serve)
	{
		venom := runner{}
		venom.Execute(initProject)
	}
}
`,
			want: []string{"main.serve"},
		},
		{
			name: "App declared by type, package variable, and helper",
			src: `package main

import (
	"context"

	"github.com/shakefu/venom"
)
` + commandFuncs + `
func version(ctx context.Context) error { return nil }

var shared = venom.New()

func newApp() *venom.App { return venom.New() }

func run(app *venom.App) {
	app.Execute(serve)
}

func main() {
	shared.Execute(initProject)
	built := newApp()
	built.Build(version)
}
`,
			want: []string{"main.serve", "main.initProject", "main.version"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := generateSources(t, map[string]string{"main.go": tt.src})
			if err != nil {
				t.Fatalf("Generate: %v", err)
			}
			if names := registeredNames(got); !reflect.DeepEqual(names, tt.want) {
				t.Errorf("registered %v, want %v\n%s", names, tt.want, got)
			}
		})
	}
}

// TestGenerateAppDeclaredInAnotherFile verifies generation@SourceDiscovery: a
// package-level App variable is recognized from a different file of the
// package.
func TestGenerateAppDeclaredInAnotherFile(t *testing.T) {
	got, err := generateSources(t, map[string]string{
		"app.go": `package main

import "github.com/shakefu/venom"

var app = venom.New()
`,
		"main.go": `package main

func serve() {}

func main() {
	app.Execute(serve)
}
`,
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if names, want := registeredNames(got), []string{"main.serve"}; !reflect.DeepEqual(names, want) {
		t.Errorf("registered %v, want %v\n%s", names, want, got)
	}
}

// TestGenerateSkipsMethods verifies generation@FunctionRegistration: a method
// sharing the discovered identifier's name is never used, even when it is
// declared before the function.
func TestGenerateSkipsMethods(t *testing.T) {
	got, err := generateSources(t, map[string]string{"main.go": `package main

import "github.com/shakefu/venom"

type server struct{}

func (s *server) serve(methodOnly string) {}

func serve(port int) {}

func main() {
	venom.Execute(serve)
}
`})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if !strings.Contains(got, `Name: "port"`) || strings.Contains(got, "methodOnly") {
		t.Errorf("registration was not built from the function declaration:\n%s", got)
	}

	_, err = generateSources(t, map[string]string{"main.go": `package main

import "github.com/shakefu/venom"

type server struct{}

func (s *server) serve() {}

func main() {
	venom.Execute(serve)
}
`})
	if want := `gen: function "serve" not found in source files`; err == nil || err.Error() != want {
		t.Errorf("method-only package: got error %v, want %q", err, want)
	}
}

// TestGenerateIsDeterministicAcrossFiles verifies generation@SourceDiscovery
// and generation@FunctionRegistration: files are processed in filename order,
// so registration order and the declaration chosen for a name declared in
// several files do not vary between runs.
func TestGenerateIsDeterministicAcrossFiles(t *testing.T) {
	sources := map[string]string{
		"a_first.go": `package main

func serve(fromFirst string) {}

func main() {
	app.Execute(alpha)
}
`,
		"b_second.go": `package main

func serve(fromSecond string) {}

func alpha() {}

func beta() {}
`,
		"c_third.go": `package main

import "github.com/shakefu/venom"

var app = venom.New()

func run() {
	venom.Execute(beta, serve)
}
`,
	}
	want := []string{"main.alpha", "main.beta", "main.serve"}
	for i := 0; i < 25; i++ {
		got, err := generateSources(t, sources)
		if err != nil {
			t.Fatalf("Generate: %v", err)
		}
		if names := registeredNames(got); !reflect.DeepEqual(names, want) {
			t.Fatalf("run %d: registered %v, want %v", i, names, want)
		}
		if !strings.Contains(got, "fromFirst") || strings.Contains(got, "fromSecond") {
			t.Fatalf("run %d: serve was not taken from the first file by name:\n%s", i, got)
		}
	}
}

// TestGenerateDiscoversChainedReceivers verifies generation@SourceDiscovery:
// the README "Version reporting" recipe, which calls Execute directly on
// venom.New(...), is discovered, as is any other receiver that is an App
// expression rather than an identifier.
func TestGenerateDiscoversChainedReceivers(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want []string
	}{
		{
			name: "README version reporting recipe",
			src: `package main

import (
	"context"

	"github.com/shakefu/venom"
)

var version = "dev"
` + commandFuncs + `
func main() {
	venom.New(venom.WithVersion(version)).Execute(serve, initProject)
}
`,
			want: []string{"main.serve", "main.initProject"},
		},
		{
			name: "parenthesized New and Build",
			src: `package main

import (
	"context"

	"github.com/shakefu/venom"
)
` + commandFuncs + `
func main() {
	(venom.New()).Build(serve)
}
`,
			want: []string{"main.serve"},
		},
		{
			name: "helper call receiver",
			src: `package main

import (
	"context"

	"github.com/shakefu/venom"
)
` + commandFuncs + `
func newApp() *venom.App { return venom.New() }

func main() {
	newApp().Execute(initProject)
}
`,
			want: []string{"main.initProject"},
		},
		{
			name: "New on another package is not venom",
			src: `package main

import (
	"context"
	"text/template"
)
` + commandFuncs + `
func main() {
	template.New("t").Execute(serve, initProject)
}
`,
			want: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := generateSources(t, map[string]string{"main.go": tt.src})
			if err != nil {
				t.Fatalf("Generate: %v", err)
			}
			if names := registeredNames(got); !reflect.DeepEqual(names, tt.want) {
				t.Errorf("registered %v, want %v\n%s", names, tt.want, got)
			}
		})
	}
}
