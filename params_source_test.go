package venom

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// recSource is a fakeSource that records every key Lookup is called with.
type recSource struct {
	*fakeSource
	lmu     sync.Mutex
	lookups []string
}

func newRecSource(vals map[string]any) *recSource {
	f := newFakeSource()
	for k, v := range vals {
		f.vals[k] = v
	}
	return &recSource{fakeSource: f}
}

func (r *recSource) Lookup(key string) (any, bool) {
	r.lmu.Lock()
	r.lookups = append(r.lookups, key)
	r.lmu.Unlock()
	return r.fakeSource.Lookup(key)
}

func (r *recSource) looked() []string {
	r.lmu.Lock()
	defer r.lmu.Unlock()
	return append([]string(nil), r.lookups...)
}

func (r *recSource) reset() {
	r.lmu.Lock()
	r.lookups = nil
	r.lmu.Unlock()
}

func (r *recSource) lookedUp(key string) bool {
	for _, k := range r.looked() {
		if k == key {
			return true
		}
	}
	return false
}

// psGot records the values the parameter-source test commands received.
var psGot struct {
	ran      bool
	port     int
	host     string
	tags     []string
	timeout  time.Duration
	name     string
	workers  int
	token    string
	srcAfter *recSource // when set, psServe changes this source mid-run
}

func psServe(ctx context.Context, port int, host string, tags []string, timeout time.Duration, name string) error {
	psGot.ran, psGot.port, psGot.host, psGot.tags, psGot.timeout, psGot.name = true, port, host, tags, timeout, name
	if s := psGot.srcAfter; s != nil {
		s.Set("myapp.port", json.Number("1"))
	}
	return nil
}

func psOther(ctx context.Context, workers int) error {
	psGot.ran, psGot.workers = true, workers
	return nil
}

func psNeed(ctx context.Context, token string) error {
	psGot.ran, psGot.token = true, token
	return nil
}

func init() {
	Register(&FuncMeta{
		FullName:    funcName(psServe),
		CommandPath: []string{"ps-serve"},
		Params: []ParamMeta{
			{Name: "port", Type: "int", FlagName: "port", Default: "8080"},
			{Name: "host", Type: "string", FlagName: "host", Default: "localhost"},
			{Name: "tags", Type: "[]string", FlagName: "tags"},
			{Name: "timeout", Type: "time.Duration", FlagName: "timeout", Default: "5s"},
		},
		PositionalArgs: []PositionalArgMeta{
			{Name: "name", Type: "string", Position: 0, Cardinality: ArgOptional, Default: "anon"},
		},
	})
	Register(&FuncMeta{
		FullName:    funcName(psOther),
		CommandPath: []string{"ps-other"},
		Params:      []ParamMeta{{Name: "workers", Type: "int", FlagName: "workers", Default: "4"}},
	})
	Register(&FuncMeta{
		FullName:    funcName(psNeed),
		CommandPath: []string{"ps-need"},
		Params:      []ParamMeta{{Name: "token", Type: "string", FlagName: "token", Required: true}},
	})
}

// psApp builds an App over the parameter-source test commands with its own
// empty settings registry and no config file, plus extra options.
func psApp(t *testing.T, extra ...Option) *App {
	t.Helper()
	base := []Option{WithName("myapp"), WithConfigPaths(t.TempDir()), WithConfigName("cfg"), WithSettings(NewSettings())}
	return New(append(base, extra...)...)
}

// psExec builds app and dispatches args, resetting psGot first.
func psExec(t *testing.T, app *App, args ...string) error {
	t.Helper()
	root, _, err := app.Build(psServe, psOther, psNeed)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return psDispatch(root, args...)
}

func psDispatch(root interface {
	SetOut(io.Writer)
	SetErr(io.Writer)
	SetArgs([]string)
	Execute() error
}, args ...string) error {
	psGot.ran, psGot.port, psGot.host, psGot.tags, psGot.timeout, psGot.name = false, 0, "", nil, 0, ""
	psGot.workers, psGot.token = 0, ""
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	root.SetArgs(args)
	return root.Execute()
}

// TestParamSourceUsedWhenNoHigherLayer: with no flag, env or config value,
// each parameter takes its converted Source value under <app>.<flag>, as a
// plain value that a source change does not alter: neither a new value set
// during the run nor a []string the source holds and mutates in place.
//
// yass: parameters@ParameterSource::INPUT[1]#a4f3d0b2
// yass: parameters@ParameterSource::INPUT[2]#8b8976ee
// yass: parameters@ParameterSource::RETURN[1]#a2cb30ca
// yass: parameters@ParameterSource::RETURN[2]#485c1887
// yass: runtime@Configuration::RETURN[3]#ab356145
func TestParamSourceUsedWhenNoHigherLayer(t *testing.T) {
	src := newRecSource(map[string]any{
		"myapp.port":    json.Number("9090"),
		"myapp.host":    "src-host",
		"myapp.tags":    []any{"a", "b"},
		"myapp.timeout": "1m",
	})
	psGot.srcAfter = src
	defer func() { psGot.srcAfter = nil }()
	if err := psExec(t, psApp(t, WithSource(src)), "ps-serve"); err != nil {
		t.Fatal(err)
	}
	if !psGot.ran || psGot.port != 9090 || psGot.host != "src-host" ||
		!reflect.DeepEqual(psGot.tags, []string{"a", "b"}) || psGot.timeout != time.Minute {
		t.Fatalf("got %+v, want the source values", psGot)
	}
	if v, _ := src.fakeSource.Lookup("myapp.port"); v != json.Number("1") {
		t.Fatalf("source not changed mid-run: %v", v)
	}
	if psGot.port != 9090 {
		t.Errorf("port = %d after a source change, want 9090", psGot.port)
	}

	held := []string{"x", "y"}
	src.Set("myapp.tags", held)
	if err := psExec(t, psApp(t, WithSource(src)), "ps-serve"); err != nil {
		t.Fatal(err)
	}
	held[0] = "mutated"
	if !reflect.DeepEqual(psGot.tags, []string{"x", "y"}) {
		t.Errorf("tags = %v after the source's slice changed, want [x y]", psGot.tags)
	}
}

// TestParamSourceEmbedderDefault: resolution writes nothing into viper, so a
// default the embedder sets on the viper instance Build returned, between
// dispatches, outranks the Source and survives the source dropping the key;
// a Set made after resolution, before the command function runs, wins too.
//
// yass: parameters@ParameterSource::RETURN[1]#a2cb30ca
// yass: parameters@ParameterSource::RETURN[4]#925a0013
// yass: parameters@ParameterSource::INVARIANT[8]#bc287212
func TestParamSourceEmbedderDefault(t *testing.T) {
	src := newRecSource(map[string]any{"myapp.port": 9090})
	root, v, err := psApp(t, WithSource(src)).Build(psServe, psOther, psNeed)
	if err != nil {
		t.Fatal(err)
	}
	noNils := func(when string) {
		t.Helper()
		for _, k := range v.AllKeys() {
			if v.Get(k) == nil {
				t.Errorf("%s: viper key %q holds nil", when, k)
			}
		}
	}
	if err := psDispatch(root, "ps-serve"); err != nil {
		t.Fatal(err)
	}
	if psGot.port != 9090 {
		t.Fatalf("first run: port = %d, want 9090 from the source", psGot.port)
	}
	if v.IsSet("port") {
		t.Errorf("viper reports port set after resolution: %v", v.Get("port"))
	}
	noNils("after the first run")

	v.SetDefault("port", 5555)
	src.reset()
	if err := psDispatch(root, "ps-serve"); err != nil {
		t.Fatal(err)
	}
	if psGot.port != 5555 {
		t.Errorf("after SetDefault: port = %d, want the embedder's 5555", psGot.port)
	}
	if src.lookedUp("myapp.port") {
		t.Error("Lookup called for a parameter the embedder's default supplies")
	}
	src.Delete("myapp.port")
	if err := psDispatch(root, "ps-serve"); err != nil {
		t.Fatal(err)
	}
	if psGot.port != 5555 {
		t.Errorf("after the source dropped the key: port = %d, want 5555", psGot.port)
	}
	noNils("after the source dropped the key")

	src.Set("myapp.host", "src-host")
	serve, _, err := root.Find([]string{"ps-serve"})
	if err != nil {
		t.Fatal(err)
	}
	serve.PreRunE = func(*cobra.Command, []string) error { v.Set("host", "late-set"); return nil }
	if err := psDispatch(root, "ps-serve"); err != nil {
		t.Fatal(err)
	}
	if psGot.host != "late-set" {
		t.Errorf("host = %q, want the value Set after resolution", psGot.host)
	}
}

// TestParamSourceNotKeptAcrossDispatches: a Source value kept for one
// dispatch is never handed to a later one, even when a replaced root hook
// skips resolution.
//
// yass: parameters@ParameterSource::RETURN[5]#fca48660
func TestParamSourceNotKeptAcrossDispatches(t *testing.T) {
	src := newRecSource(map[string]any{"myapp.port": 9090})
	root, _, err := psApp(t, WithSource(src)).Build(psServe, psOther, psNeed)
	if err != nil {
		t.Fatal(err)
	}
	if err := psDispatch(root, "ps-serve"); err != nil {
		t.Fatal(err)
	}
	if psGot.port != 9090 {
		t.Fatalf("port = %d, want 9090 from the source", psGot.port)
	}
	root.PersistentPreRunE = func(*cobra.Command, []string) error { return nil }
	if err := psDispatch(root, "ps-serve"); err != nil {
		t.Fatal(err)
	}
	if psGot.port != 8080 {
		t.Errorf("port = %d without resolution, want the annotation default 8080", psGot.port)
	}
}

// TestParamSourceHigherLayersWin: a flag, environment variable, config-file
// value or extension Set/SetDefault outranks the Source, and the source is
// not consulted for that parameter.
//
// yass: parameters@ParameterSource::RETURN[1]#a2cb30ca
func TestParamSourceHigherLayersWin(t *testing.T) {
	vals := map[string]any{"myapp.port": 9090}
	cases := []struct {
		name  string
		setup func(t *testing.T) []Option
		args  []string
		want  int
	}{
		{"flag", nil, []string{"ps-serve", "--port", "1111"}, 1111},
		{"flag zero", nil, []string{"ps-serve", "--port", "0"}, 0},
		{"env", func(t *testing.T) []Option { t.Setenv("MYAPP_PORT", "2222"); return nil }, nil, 2222},
		{"empty env allowed", func(t *testing.T) []Option {
			t.Setenv("MYAPP_PORT", "")
			return []Option{WithAllowEmptyEnv(true)}
		}, nil, 0},
		{"config", func(t *testing.T) []Option { return writeConfig(t, "port: 3333\n") }, nil, 3333},
		{"viper Set", func(t *testing.T) []Option {
			return []Option{WithViper(func(v *viper.Viper) error { v.Set("port", 4444); return nil })}
		}, nil, 4444},
		{"viper SetDefault", func(t *testing.T) []Option {
			return []Option{WithViper(func(v *viper.Viper) error { v.SetDefault("port", 5555); return nil })}
		}, nil, 5555},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := newRecSource(vals)
			var o []Option
			if tc.setup != nil {
				o = tc.setup(t)
			}
			args := tc.args
			if args == nil {
				args = []string{"ps-serve"}
			}
			if err := psExec(t, psApp(t, append(o, WithSource(src))...), args...); err != nil {
				t.Fatal(err)
			}
			if psGot.port != tc.want {
				t.Errorf("port = %d, want %d", psGot.port, tc.want)
			}
			if src.lookedUp("myapp.port") {
				t.Error("Lookup called for a parameter a higher layer supplied")
			}
		})
	}

	// An empty environment variable counts as unset by default, so the source applies.
	t.Run("empty env ignored", func(t *testing.T) {
		t.Setenv("MYAPP_PORT", "")
		if err := psExec(t, psApp(t, WithSource(newRecSource(vals))), "ps-serve"); err != nil {
			t.Fatal(err)
		}
		if psGot.port != 9090 {
			t.Errorf("port = %d, want 9090 from the source", psGot.port)
		}
	})
}

// TestParamSourceMissingKey: a key the source lacks leaves the annotation
// default in place.
//
// yass: parameters@ParameterSource::RETURN[1]#a2cb30ca
func TestParamSourceMissingKey(t *testing.T) {
	src := newRecSource(nil)
	if err := psExec(t, psApp(t, WithSource(src)), "ps-serve"); err != nil {
		t.Fatal(err)
	}
	if psGot.port != 8080 || psGot.host != "localhost" || psGot.timeout != 5*time.Second || len(psGot.tags) != 0 {
		t.Errorf("got %+v, want annotation defaults", psGot)
	}
	want := []string{"myapp.port", "myapp.host", "myapp.tags", "myapp.timeout"}
	if got := src.looked(); !reflect.DeepEqual(got, want) {
		t.Errorf("lookups = %v, want %v", got, want)
	}
}

// TestParamSourceEachDispatch: dispatching the same Build artifacts again
// reads the source afresh.
//
// yass: parameters@ParameterSource::RETURN[1]#a2cb30ca
func TestParamSourceEachDispatch(t *testing.T) {
	src := newRecSource(map[string]any{"myapp.port": 9090})
	root, _, err := psApp(t, WithSource(src)).Build(psServe, psOther, psNeed)
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		set  any // nil deletes the key
		want int
	}{{nil, 8080}, {7070, 7070}, {9090, 9090}} {
		if step.set == nil {
			src.Delete("myapp.port")
		} else {
			src.Set("myapp.port", step.set)
		}
		if err := psDispatch(root, "ps-serve"); err != nil {
			t.Fatal(err)
		}
		if psGot.port != step.want {
			t.Errorf("source %v: port = %d, want %d", step.set, psGot.port, step.want)
		}
	}
}

// TestParamSourceBadValue: a value that does not convert is logged once as
// a warning carrying the value unredacted, the annotation default applies
// and the command still runs.
//
// yass: parameters@ParameterSource::ERROR[1]#5eb9c038
// yass: parameters@ParameterSource::ERROR[2]#b84350a8
// yass: parameters@ParameterSource::ERROR[3]#01535c0b
// yass: parameters@ParameterSource::ERROR[6]#bc66c4ba
func TestParamSourceBadValue(t *testing.T) {
	src := newRecSource(map[string]any{"myapp.port": "many", "myapp.timeout": 30})
	logger, buf, mu := captureLogger()
	root, _, err := psApp(t, WithSource(src), WithLogger(logger)).Build(psServe, psOther, psNeed)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := psDispatch(root, "ps-serve"); err != nil {
			t.Fatalf("dispatch %d: %v", i, err)
		}
		if !psGot.ran || psGot.port != 8080 || psGot.timeout != 5*time.Second {
			t.Fatalf("dispatch %d: got %+v, want defaults and a run", i, psGot)
		}
	}
	mu.Lock()
	out := buf.String()
	mu.Unlock()
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 2 {
		t.Fatalf("want one warning per bad key, got:\n%s", out)
	}
	for _, want := range []string{"level=WARN", "flag=port", "source_key=myapp.port", "value=many", "error="} {
		if !strings.Contains(lines[0]+lines[1], want) {
			t.Errorf("warnings lack %q:\n%s", want, out)
		}
	}
	if !strings.Contains(out, "source_key=myapp.timeout") {
		t.Errorf("no warning for timeout:\n%s", out)
	}

	// Without WithLogger the warning goes to slog.Default.
	dl, dbuf, dmu := captureLogger()
	prev := slog.Default()
	slog.SetDefault(dl)
	defer slog.SetDefault(prev)
	if err := psExec(t, psApp(t, WithSource(newRecSource(map[string]any{"myapp.port": "many"}))), "ps-serve"); err != nil {
		t.Fatal(err)
	}
	dmu.Lock()
	defer dmu.Unlock()
	if !strings.Contains(dbuf.String(), "source_key=myapp.port") {
		t.Errorf("default logger got %q", dbuf.String())
	}
}

// TestParamSourcePrefix: WithSourcePrefix changes the parameter source key
// as it does for settings; an empty prefix reads the bare flag name.
//
// yass: parameters@ParameterSource::INPUT[2]#8b8976ee
func TestParamSourcePrefix(t *testing.T) {
	vals := map[string]any{"myapp.port": 1, "svc.port": 2, "port": 3}
	for _, tc := range []struct {
		opts []Option
		want int
	}{
		{nil, 1},
		{[]Option{WithSourcePrefix("svc")}, 2},
		{[]Option{WithSourcePrefix("")}, 3},
	} {
		src := newRecSource(vals)
		if err := psExec(t, psApp(t, append(tc.opts, WithSource(src))...), "ps-serve"); err != nil {
			t.Fatal(err)
		}
		if psGot.port != tc.want {
			t.Errorf("%d options: port = %d, want %d", len(tc.opts), psGot.port, tc.want)
		}
	}
}

// TestParamSourceRequired: a Source value satisfies a required flag.
//
// yass: parameters@ParameterSource::RETURN[3]#d23a4e6b
func TestParamSourceRequired(t *testing.T) {
	if err := psExec(t, psApp(t, WithSource(newRecSource(map[string]any{"myapp.token": "s3"}))), "ps-need"); err != nil {
		t.Fatal(err)
	}
	if psGot.token != "s3" {
		t.Errorf("token = %q, want s3", psGot.token)
	}
	err := psExec(t, psApp(t, WithSource(newRecSource(nil))), "ps-need")
	if err == nil || err.Error() != `required flag "token" not set` {
		t.Errorf("err = %v, want required flag error", err)
	}
	err = psExec(t, psApp(t, WithSource(newRecSource(map[string]any{"myapp.token": ""}))), "ps-need")
	if err == nil || err.Error() != `required flag "token" not set` {
		t.Errorf("zero source value: err = %v, want required flag error", err)
	}
}

// TestParamSourceRequiredBadValue: a required parameter whose Source value
// does not convert falls back to its default, and RequiredFlagPolicy judges
// that fallback: with no default the command fails as unset.
//
// yass: parameters@ParameterSource::ERROR[4]#ef7dc8e8
func TestParamSourceRequiredBadValue(t *testing.T) {
	logger, _, _ := captureLogger()
	src := newRecSource(map[string]any{"myapp.token": []any{1}})
	err := psExec(t, psApp(t, WithSource(src), WithLogger(logger)), "ps-need")
	if err == nil || err.Error() != `required flag "token" not set` || psGot.ran {
		t.Errorf("err = %v, ran = %v; want the required flag error", err, psGot.ran)
	}
}

// TestParamSourcePositional: a positional argument is never looked up.
//
// yass: parameters@ParameterSource::INVARIANT[4]#94359d77
// yass: parameters@ValueResolution::INVARIANT[1]#4b3f77ed
func TestParamSourcePositional(t *testing.T) {
	src := newRecSource(map[string]any{"myapp.name": "from-source"})
	if err := psExec(t, psApp(t, WithSource(src)), "ps-serve"); err != nil {
		t.Fatal(err)
	}
	if psGot.name != "anon" {
		t.Errorf("name = %q, want the annotation default", psGot.name)
	}
	if src.lookedUp("myapp.name") {
		t.Error("Lookup called for a positional argument")
	}
}

// TestParamSourceNotForHelp: help, version and completion never call Lookup.
//
// yass: parameters@ParameterSource::INVARIANT[3]#6ea85134
func TestParamSourceNotForHelp(t *testing.T) {
	src := newRecSource(map[string]any{"myapp.port": 9090})
	app := psApp(t, WithSource(src), WithVersion("1.2.3"))
	for _, args := range [][]string{
		{"--help"}, {"ps-serve", "--help"}, {"ps-serve", "-h"}, {"--version"}, {"help"}, {"help", "ps-serve"},
		{"completion", "bash"}, {"__complete", "ps-serve", "--"}, {"__completeNoDesc", "ps-serve", ""},
	} {
		src.reset()
		if err := psExec(t, app, args...); err != nil {
			t.Errorf("%v: %v", args, err)
		}
		if got := src.looked(); len(got) > 0 {
			t.Errorf("%v: Lookup called with %v", args, got)
		}
	}
}

// TestParamSourceNotForMan: the man command fang adds under Execute never
// calls Lookup. It runs through run, which Execute wraps, with os.Args and
// os.Stdout swapped for the call.
//
// yass: parameters@ParameterSource::INVARIANT[3]#6ea85134
func TestParamSourceNotForMan(t *testing.T) {
	src := newRecSource(map[string]any{"myapp.port": 9090})
	app := psApp(t, WithSource(src), WithVersion("1.2.3"))
	out, err := os.Create(t.TempDir() + "/man.out")
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	oldArgs, oldOut := os.Args, os.Stdout
	os.Args, os.Stdout = []string{"myapp", "man"}, out
	err = app.run(context.Background(), []interface{}{psServe, psOther, psNeed})
	os.Args, os.Stdout = oldArgs, oldOut
	if err != nil {
		t.Fatalf("man: %v", err)
	}
	if fi, _ := out.Stat(); fi == nil || fi.Size() == 0 {
		t.Error("man wrote no page, so the man command did not run")
	}
	if got := src.looked(); len(got) > 0 {
		t.Errorf("man: Lookup called with %v", got)
	}
}

// TestParamSourceExecutingCommandOnly: only the executing command's
// parameters are looked up, and resolution neither subscribes to nor
// loads the source.
//
// yass: parameters@ParameterSource::INVARIANT[2]#aadd6b57
// yass: parameters@ParameterSource::INVARIANT[6]#d60ad77c
// yass: settings@Source::INVARIANT[4]#23472bde
func TestParamSourceExecutingCommandOnly(t *testing.T) {
	src := newRecSource(map[string]any{"myapp.workers": 9, "myapp.port": 9090})
	root, _, err := psApp(t, WithSource(src)).Build(psServe, psOther, psNeed)
	if err != nil {
		t.Fatal(err)
	}
	subs := src.subscribers()
	if err := psDispatch(root, "ps-other"); err != nil {
		t.Fatal(err)
	}
	if psGot.workers != 9 {
		t.Errorf("workers = %d, want 9", psGot.workers)
	}
	if got := src.looked(); !reflect.DeepEqual(got, []string{"myapp.workers"}) {
		t.Errorf("lookups = %v, want only myapp.workers", got)
	}
	if src.subscribers() != subs {
		t.Errorf("subscribers %d -> %d during dispatch", subs, src.subscribers())
	}
}

// TestParamSourceConfigCommandScope: the executing-command rule binds
// dispatch only. On one root the built-in config command's listing looks up
// every command's plain flag parameters, never a positional argument, and
// config get looks up only the parameters its KEY names; a command dispatched
// afterwards still looks up nothing but its own parameters.
//
// yass: parameters@ParameterSource::INVARIANT[2]#aadd6b57
// yass: settings@Source::INVARIANT[4]#23472bde
// yass: settings@Source::INVARIANT[5]#cbe2a846
// yass: settings@ConfigCommand::INVARIANT[4]#74deb237
func TestParamSourceConfigCommandScope(t *testing.T) {
	cfgUnsetenv(t, "MYAPP_PORT", "MYAPP_HOST", "MYAPP_TAGS", "MYAPP_TIMEOUT", "MYAPP_WORKERS", "MYAPP_TOKEN")
	src := newRecSource(map[string]any{"myapp.workers": 9, "myapp.port": 9090, "myapp.token": "tok", "myapp.name": "pos"})
	root, _, err := psApp(t, WithSource(src), WithConfigCommand("")).Build(psServe, psOther, psNeed)
	if err != nil {
		t.Fatal(err)
	}
	subs := src.subscribers()
	if got := src.looked(); len(got) > 0 {
		t.Fatalf("preparation looked up %v; no command has run", got)
	}

	if err := psDispatch(root, "config", "list"); err != nil {
		t.Fatal(err)
	}
	got := src.looked()
	sort.Strings(got)
	want := []string{"myapp.host", "myapp.port", "myapp.tags", "myapp.timeout", "myapp.token", "myapp.workers"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("config list lookups = %v, want every plain flag parameter once: %v", got, want)
	}
	if psGot.ran {
		t.Error("config list ran a command function")
	}

	src.reset()
	if err := psDispatch(root, "config", "get", "workers"); err != nil {
		t.Fatal(err)
	}
	if got := src.looked(); !reflect.DeepEqual(got, []string{"myapp.workers"}) {
		t.Errorf("config get workers lookups = %v, want only myapp.workers", got)
	}
	src.reset()
	if err := psDispatch(root, "config", "get", "name"); err == nil {
		t.Error("config get name: a positional argument resolved as a parameter")
	}
	if got := src.looked(); len(got) > 0 {
		t.Errorf("config get name lookups = %v, want none for a positional argument", got)
	}

	// Dispatch after the config command stays scoped to the executing command.
	src.reset()
	if err := psDispatch(root, "ps-other"); err != nil {
		t.Fatal(err)
	}
	if psGot.workers != 9 {
		t.Errorf("workers = %d, want 9", psGot.workers)
	}
	if got := src.looked(); !reflect.DeepEqual(got, []string{"myapp.workers"}) {
		t.Errorf("ps-other lookups = %v, want only myapp.workers", got)
	}
	if src.subscribers() != subs {
		t.Errorf("subscribers %d -> %d; the config command must not subscribe", subs, src.subscribers())
	}
}

// TestParamSourceDeferredSettingsError: when a deferred settings load error
// stops the command, no parameter is looked up.
//
// yass: parameters@ParameterSource::INVARIANT[7]#7fd87319
func TestParamSourceDeferredSettingsError(t *testing.T) {
	reg := NewSettings()
	DefineSetting(reg, "count", SettingSpec[int]{})
	t.Setenv("MYAPP_COUNT", "many")
	src := newRecSource(map[string]any{"myapp.port": 9090})
	err := psExec(t, psApp(t, WithSettings(reg), WithSource(src)), "ps-serve")
	if err == nil || psGot.ran {
		t.Fatalf("err = %v, ran = %v; want the deferred settings error", err, psGot.ran)
	}
	if got := src.looked(); len(got) > 0 {
		t.Errorf("Lookup called with %v", got)
	}
}

// TestParamSourceNoSource: without a Source parameters resolve as before.
//
// yass: parameters@ParameterSource::INVARIANT[1]#d6d3fec0
func TestParamSourceNoSource(t *testing.T) {
	if err := psExec(t, psApp(t), "ps-serve"); err != nil {
		t.Fatal(err)
	}
	if psGot.port != 8080 || psGot.host != "localhost" {
		t.Errorf("got %+v, want annotation defaults", psGot)
	}
	t.Setenv("MYAPP_PORT", "2222")
	if err := psExec(t, psApp(t), "ps-serve"); err != nil {
		t.Fatal(err)
	}
	if psGot.port != 2222 {
		t.Errorf("port = %d, want env 2222", psGot.port)
	}
}

// TestParamSourceNameClash: with a Source, a setting whose source key equals
// a flag parameter's, or overlaps it as a dotted prefix either way, fails
// Build; without a Source the same declarations build.
//
// yass: settings@AppSettings::ERROR[4]#f29596d4
// yass: settings@AppSettings::ERROR[5]#4c678383
// yass: settings@AppSettings::ERROR[8]#910ee41b
func TestParamSourceNameClash(t *testing.T) {
	cases := []struct {
		name    string
		declare func(reg *Settings)
		opts    []Option
		want    string
	}{
		{"equal via SourceKey", func(reg *Settings) {
			DefineSetting(reg, "listen", SettingSpec[int]{SourceKey: "myapp.port"})
		}, nil, `venom: setting "listen" and flag "port" share source key "myapp.port"`},
		{"equal via Namespace", func(reg *Settings) {
			DefineSetting(reg, "port", SettingSpec[int]{Namespace: "svc"})
		}, []Option{WithSourcePrefix("svc")}, `venom: setting "svc.port" and flag "port" share source key "svc.port"`},
		{"flag is prefix", func(reg *Settings) {
			DefineSetting(reg, "port.max", SettingSpec[int]{Namespace: "myapp"})
		}, nil, `venom: setting "myapp.port.max" (source key "myapp.port.max") and flag "port" (source key "myapp.port") overlap: one source key is a prefix of the other`},
		{"setting is prefix", func(reg *Settings) {
			DefineSetting(reg, "everything", SettingSpec[string]{SourceKey: "myapp"})
		}, nil, `venom: setting "everything" (source key "myapp") and flag "port" (source key "myapp.port") overlap: one source key is a prefix of the other`},
		{"bare prefix", func(reg *Settings) {
			DefineSetting(reg, "ttl", SettingSpec[int]{SourceKey: "timeout.ttl"})
		}, []Option{WithSourcePrefix("")}, `venom: setting "ttl" (source key "timeout.ttl") and flag "timeout" (source key "timeout") overlap: one source key is a prefix of the other`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reg := NewSettings()
			tc.declare(reg)
			root, v, err := psApp(t, append(tc.opts, WithSettings(reg), WithSource(newRecSource(nil)))...).Build(psServe, psOther, psNeed)
			if err == nil || err.Error() != tc.want {
				t.Fatalf("Build error = %v, want %q", err, tc.want)
			}
			if root != nil || v != nil {
				t.Error("Build returned artifacts with an error")
			}
			if _, _, err := psApp(t, append(tc.opts, WithSettings(reg))...).Build(psServe, psOther, psNeed); err != nil {
				t.Errorf("without a Source: %v", err)
			}
		})
	}
	reg := NewSettings()
	DefineSetting(reg, "port", SettingSpec[int]{Namespace: "other"})
	if _, _, err := psApp(t, WithSettings(reg), WithSource(newRecSource(nil))).Build(psServe, psOther, psNeed); err != nil {
		t.Errorf("non-clashing namespaced setting: %v", err)
	}
}

// TestParamSourceClashOrder: an app-relative setting port or port.max with a
// Source configured meets both the flag_collision and a source-key condition
// against flag port; flag_collision is the one returned.
//
// yass: settings@AppSettings::ERROR[6]#ab5c80fa
func TestParamSourceClashOrder(t *testing.T) {
	for key, want := range map[string]string{
		"port":     `venom: setting "port" collides with flag "port"`,
		"port.max": `venom: setting "port.max" collides with flag "port"`,
	} {
		reg := NewSettings()
		DefineSetting(reg, key, SettingSpec[int]{})
		_, _, err := psApp(t, WithSettings(reg), WithSource(newRecSource(nil))).Build(psServe, psOther, psNeed)
		if err == nil || err.Error() != want {
			t.Errorf("setting %q: Build error = %v, want %q", key, err, want)
		}
	}
}

// psDup* share the command path ps-dup with a same-named flag of different
// types, which preparation rejects.
var psDupGot any

func psDupA(ctx context.Context, port int) error   { psDupGot = port; return nil }
func psDupB(ctx context.Context, port int64) error { psDupGot = port; return nil }

func init() {
	Register(&FuncMeta{
		FullName:    funcName(psDupA),
		CommandPath: []string{"ps-dup"},
		Params:      []ParamMeta{{Name: "port", Type: "int", FlagName: "port", Default: "1"}},
	})
	Register(&FuncMeta{
		FullName:    funcName(psDupB),
		CommandPath: []string{"ps-dup"},
		Params:      []ParamMeta{{Name: "port", Type: "int64", FlagName: "port", Default: "2"}},
	})
}

// TestDuplicateCommandPathIsRejected: two functions that map to the same
// command path, or one function supplied twice, abort preparation with the
// duplicate_command_path error and no artifacts.
//
// yass: runtime@App.Build::ERROR[5]#39c856dd
func TestDuplicateCommandPathIsRejected(t *testing.T) {
	for name, fns := range map[string][]any{
		"two functions": {psDupA, psDupB},
		"same function": {psDupA, psDupA},
	} {
		t.Run(name, func(t *testing.T) {
			root, v, err := psApp(t).Build(fns...)
			if root != nil || v != nil {
				t.Errorf("artifacts = %v, %v, want nil", root, v)
			}
			want := fmt.Sprintf("venom: functions %s and %s both map to command %q",
				funcName(fns[0]), funcName(fns[1]), "ps-dup")
			if err == nil || err.Error() != want {
				t.Errorf("err = %v, want %s", err, want)
			}
		})
	}
}
