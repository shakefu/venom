package gen

import (
	"reflect"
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
