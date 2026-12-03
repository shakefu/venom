package venom

import (
	"bytes"
	"context"
	"io"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// lvGot records what the live-parameter test commands received.
var lvGot struct {
	ran      bool
	workers  *Setting[int]
	token    *Setting[string]
	password string
	port     int
	during   func(workers *Setting[int]) // when set, lvServe calls it mid-run
}

func lvServe(ctx context.Context, workers *Setting[int], port int) error {
	lvGot.ran, lvGot.workers, lvGot.port = true, workers, port
	if f := lvGot.during; f != nil {
		f(workers)
	}
	return nil
}

func lvOther(ctx context.Context, workers *Setting[int]) error {
	lvGot.ran, lvGot.workers = true, workers
	return nil
}

func lvNeed(ctx context.Context, token *Setting[string]) error {
	lvGot.ran, lvGot.token = true, token
	return nil
}

func lvSecret(ctx context.Context, password string, pin int) error {
	lvGot.ran, lvGot.password = true, password
	return nil
}

// Commands whose live parameter "workers" conflicts with lvServe's.
func lvConflictType(ctx context.Context, workers *Setting[int64]) error  { return nil }
func lvConflictDefault(ctx context.Context, workers *Setting[int]) error { return nil }
func lvConflictDesc(ctx context.Context, workers *Setting[int]) error    { return nil }
func lvConflictSecret(ctx context.Context, workers *Setting[int]) error  { return nil }
func lvPlainWorkers(ctx context.Context, workers int) error              { return nil }
func lvBadType(ctx context.Context, odd any) error                       { return nil }
func lvMax(ctx context.Context, maxWorkers *Setting[int]) error          { return nil }
func lvMaxPlain(ctx context.Context, maxWorkers int) error               { return nil }

var lvWorkers = ParamMeta{Name: "workers", Type: "int", FlagName: "workers", Short: "w", Default: "16", Desc: "how many workers", Live: true}

func init() {
	Register(&FuncMeta{
		FullName:    funcName(lvServe),
		CommandPath: []string{"lv-serve"},
		Params: []ParamMeta{
			lvWorkers,
			{Name: "port", Type: "int", FlagName: "port", Default: "8080"},
		},
	})
	// Same declaration as lvServe's, but -w is not given: short and
	// required are flag attributes, not part of the shared setting.
	other := lvWorkers
	other.Short = ""
	Register(&FuncMeta{FullName: funcName(lvOther), CommandPath: []string{"lv-other"}, Params: []ParamMeta{other}})
	Register(&FuncMeta{
		FullName:    funcName(lvNeed),
		CommandPath: []string{"lv-need"},
		Params:      []ParamMeta{{Name: "token", Type: "string", FlagName: "token", Desc: "API token", Required: true, Secret: true, Live: true}},
	})
	Register(&FuncMeta{
		FullName:    funcName(lvSecret),
		CommandPath: []string{"lv-secret"},
		Params: []ParamMeta{
			{Name: "password", Type: "string", FlagName: "password", Default: "hunter2", Secret: true},
			{Name: "pin", Type: "int", FlagName: "pin", Secret: true},
		},
	})
	conflict := func(fn any, mod func(*ParamMeta)) {
		p := lvWorkers
		mod(&p)
		Register(&FuncMeta{FullName: funcName(fn), CommandPath: []string{"lv-conflict"}, Params: []ParamMeta{p}})
	}
	conflict(lvConflictType, func(p *ParamMeta) { p.Type = "int64" })
	conflict(lvConflictDefault, func(p *ParamMeta) { p.Default = "8" })
	conflict(lvConflictDesc, func(p *ParamMeta) { p.Desc = "other words" })
	conflict(lvConflictSecret, func(p *ParamMeta) { p.Secret = true })
	conflict(lvPlainWorkers, func(p *ParamMeta) { p.Live = false })
	Register(&FuncMeta{
		FullName:    funcName(lvBadType),
		CommandPath: []string{"lv-bad"},
		Params:      []ParamMeta{{Name: "odd", Type: "map[string]int", FlagName: "odd", Live: true}},
	})
	Register(&FuncMeta{
		FullName:    funcName(lvMax),
		CommandPath: []string{"lv-max"},
		Params:      []ParamMeta{{Name: "maxWorkers", Type: "int", FlagName: "max-workers", Live: true}},
	})
	Register(&FuncMeta{
		FullName:    funcName(lvMaxPlain),
		CommandPath: []string{"lv-max-plain"},
		Params:      []ParamMeta{{Name: "max_workers", Type: "int", FlagName: "max_workers"}},
	})
}

// lvApp builds an App named myapp over reg with no config file.
func lvApp(t *testing.T, reg *Settings, extra ...Option) *App {
	t.Helper()
	base := []Option{WithName("myapp"), WithConfigPaths(t.TempDir()), WithConfigName("cfg"), WithSettings(reg)}
	return New(append(base, extra...)...)
}

// lvRun builds app over lvServe, lvOther, lvNeed and lvSecret and
// dispatches args.
func lvRun(t *testing.T, app *App, args ...string) error {
	t.Helper()
	root, _, err := app.Build(lvServe, lvOther, lvNeed, lvSecret)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return lvDispatchRoot(root, args...)
}

// lvDispatchRoot resets lvGot (but not its during hook) and dispatches args.
func lvDispatchRoot(root *cobra.Command, args ...string) error {
	lvGot.ran, lvGot.workers, lvGot.token, lvGot.password, lvGot.port = false, nil, nil, "", 0
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	root.SetArgs(args)
	return root.Execute()
}

// TestLiveParamLayers: a live parameter's handle resolves flag > env >
// config file > source > default, and List and Info report the layer.
//
// yass: parameters@LiveParameter::INPUT[1]#c8a8508b
// yass: parameters@LiveParameter::RETURN[2]#21410a40
// yass: parameters@LiveParameter::RETURN[3]#28bde6a4
// yass: parameters@LiveParameter::RETURN[5]#5c93559a
// yass: parameters@LiveParameter::SIDE-EFFECT[1]#7cb64bc6
// yass: parameters@LiveParameter::INVARIANT[1]#9b8c836a
// yass: parameters@ValueResolution::RETURN[2]#5839cd59
// yass: runtime@Configuration::RETURN[4]#7fcf6ccd
// yass: settings@Settings.List::RETURN[2]#f9f2ef57
func TestLiveParamLayers(t *testing.T) {
	src := map[string]any{"myapp.workers": 7}
	cases := []struct {
		name  string
		setup func(t *testing.T) []Option
		src   map[string]any
		args  []string
		want  int
		layer Layer
	}{
		{"flag", nil, src, []string{"lv-serve", "--workers", "3"}, 3, LayerFlag},
		{"short flag", nil, src, []string{"lv-serve", "-w", "4"}, 4, LayerFlag},
		{"flag zero", nil, src, []string{"lv-serve", "--workers", "0"}, 0, LayerFlag},
		{"env", func(t *testing.T) []Option { t.Setenv("MYAPP_WORKERS", "5"); return nil }, src, nil, 5, LayerEnv},
		{"config", func(t *testing.T) []Option { return writeConfig(t, "workers: 6\n") }, src, nil, 6, LayerConfig},
		{"source", nil, src, nil, 7, LayerSource},
		{"default", nil, nil, nil, 16, LayerDefault},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeSource()
			for k, v := range tc.src {
				f.vals[k] = v
			}
			var o []Option
			if tc.setup != nil {
				o = tc.setup(t)
			}
			args := tc.args
			if args == nil {
				args = []string{"lv-serve"}
			}
			reg := NewSettings()
			if err := lvRun(t, lvApp(t, reg, append(o, WithSource(f))...), args...); err != nil {
				t.Fatal(err)
			}
			if !lvGot.ran || lvGot.workers == nil {
				t.Fatal("command did not receive a handle")
			}
			if got := lvGot.workers.Get(); got != tc.want {
				t.Errorf("Get = %d, want %d", got, tc.want)
			}
			info := lvGot.workers.Info()
			if info.Layer != tc.layer {
				t.Errorf("layer = %q, want %q", info.Layer, tc.layer)
			}
			if info.Key != "workers" || info.ConfigKey != "workers" || info.Env != "MYAPP_WORKERS" ||
				info.SourceKey != "myapp.workers" || info.Type != "int" || info.Desc != "how many workers" ||
				info.Default != 16 {
				t.Errorf("info = %+v", info)
			}
			if list := reg.List(); len(list) != 2 || list[1].Key != "workers" || list[1].Layer != tc.layer {
				t.Errorf("List = %+v", list)
			}
		})
	}
}

// TestLiveParamSourceChange: a source change reaches Get and fires
// OnChange during the run; a flag pins the value against it.
//
// yass: parameters@LiveParameter::SIDE-EFFECT[2]#f892b000
// yass: parameters@LiveParameter::SIDE-EFFECT[3]#1e25ce66
func TestLiveParamSourceChange(t *testing.T) {
	defer func() { lvGot.during = nil }()
	for _, tc := range []struct {
		name    string
		args    []string
		want    int
		changes int
	}{
		{"unpinned", []string{"lv-serve"}, 9, 1},
		{"pinned by flag", []string{"lv-serve", "--workers", "3"}, 3, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeSource()
			f.vals["myapp.workers"] = 7
			reg := NewSettings()
			var got int
			var fired []int
			lvGot.during = func(w *Setting[int]) {
				w.OnChange(func(old, new int) { fired = append(fired, old, new) })
				f.Set("myapp.workers", 9)
				got = w.Get()
				if err := reg.Load(WithName("myapp"), WithConfigPaths(t.TempDir()), WithConfigName("cfg"), WithSource(f)); err != nil {
					t.Error(err)
				}
				reg.Detach()
				if w.Get() != got && tc.changes == 0 {
					t.Errorf("a load or Detach changed a pinned value to %d", w.Get())
				}
			}
			if err := lvRun(t, lvApp(t, reg, WithSource(f)), tc.args...); err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("Get after source change = %d, want %d", got, tc.want)
			}
			if tc.changes == 0 && len(fired) != 0 {
				t.Errorf("OnChange fired for a pinned value: %v", fired)
			}
			if tc.changes > 0 && (len(fired) < 2 || fired[0] != 7 || fired[1] != 9) {
				t.Errorf("OnChange calls = %v, want 7 -> 9 first", fired)
			}
		})
	}
}

// TestLiveParamPinClearedNextDispatch: a later dispatch of the same Build
// artifacts drops the pin when the executing command was not given the flag.
// cobra keeps a command's parsed flags between dispatches of one tree, so
// the later dispatch runs the other command.
//
// yass: parameters@LiveParameter::SIDE-EFFECT[1]#7cb64bc6
func TestLiveParamPinClearedNextDispatch(t *testing.T) {
	f := newFakeSource()
	f.vals["myapp.workers"] = 7
	root, _, err := lvApp(t, NewSettings(), WithSource(f)).Build(lvServe, lvOther)
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		args  []string
		want  int
		layer Layer
	}{
		{[]string{"lv-serve", "--workers", "3"}, 3, LayerFlag},
		{[]string{"lv-other"}, 7, LayerSource},
		{[]string{"lv-other", "--workers", "2"}, 2, LayerFlag},
	} {
		if err := lvDispatchRoot(root, step.args...); err != nil {
			t.Fatal(err)
		}
		if got, layer := lvGot.workers.Get(), lvGot.workers.Info().Layer; got != step.want || layer != step.layer {
			t.Errorf("%v: %d from %s, want %d from %s", step.args, got, layer, step.want, step.layer)
		}
	}
}

// TestLiveParamBadSourceValue: a source value that does not convert keeps
// the last good value and warns once.
//
// yass: settings@SourceUpdate::ERROR[1]#3f61b570
// yass: settings@SourceUpdate::ERROR[2]#af845ae8
func TestLiveParamBadSourceValue(t *testing.T) {
	f := newFakeSource()
	f.vals["myapp.workers"] = 7
	logger, buf, mu := captureLogger()
	reg := NewSettings()
	if err := lvRun(t, lvApp(t, reg, WithSource(f), WithLogger(logger)), "lv-serve"); err != nil {
		t.Fatal(err)
	}
	f.Set("myapp.workers", "many")
	f.Set("myapp.workers", "many")
	if got := lvGot.workers.Get(); got != 7 {
		t.Errorf("Get = %d after a bad value, want the last good 7", got)
	}
	mu.Lock()
	out := buf.String()
	mu.Unlock()
	if n := strings.Count(out, "rejected source value"); n != 1 || !strings.Contains(out, "setting=workers") || !strings.Contains(out, "value=many") {
		t.Errorf("want one warning naming the setting and value, got:\n%s", out)
	}
}

// TestLiveParamRegisteredAtBuild: Build declares every command's live
// parameters, so List, Check and Info work before any command runs.
//
// yass: parameters@LiveParameter::RETURN[1]#f095ac96
// yass: settings@AppSettings::SIDE-EFFECT[2]#6a896ac2
// yass: settings@Settings.List::RETURN[1]#7ec84d3d
func TestLiveParamRegisteredAtBuild(t *testing.T) {
	f := newFakeSource()
	f.vals["myapp.workers"] = 7
	reg := NewSettings()
	if _, _, err := lvApp(t, reg, WithSource(f)).Build(lvServe, lvOther, lvNeed, lvSecret); err != nil {
		t.Fatal(err)
	}
	list := reg.List()
	var keys []string
	for _, in := range list {
		keys = append(keys, in.Key)
	}
	if !reflect.DeepEqual(keys, []string{"token", "workers"}) {
		t.Fatalf("List keys = %v, want token and workers", keys)
	}
	if w := list[1]; w.Value != 7 || w.Layer != LayerSource {
		t.Errorf("workers = %v from %s, want 7 from source", w.Value, w.Layer)
	}
	if err := reg.Check("workers", "many"); err == nil {
		t.Error("Check accepted a bad value")
	}
	if err := reg.Check("myapp.workers", 3); err != nil {
		t.Errorf("Check by source key: %v", err)
	}
}

// TestLiveParamSharedAcrossCommands: two commands with the same live
// parameter share one setting and receive the same handle.
//
// yass: parameters@LiveParameter::RETURN[4]#04e32b15
func TestLiveParamSharedAcrossCommands(t *testing.T) {
	reg := NewSettings()
	root, _, err := lvApp(t, reg).Build(lvServe, lvOther)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(reg.List()); n != 1 {
		t.Fatalf("List has %d settings, want 1", n)
	}
	if err := lvDispatchRoot(root, "lv-serve"); err != nil {
		t.Fatal(err)
	}
	first := lvGot.workers
	if err := lvDispatchRoot(root, "lv-other"); err != nil {
		t.Fatal(err)
	}
	if lvGot.workers != first {
		t.Error("the two commands received different handles")
	}
}

// TestLiveParamDeclarationErrors: conflicting declarations fail
// preparation with the catalogued message and declare nothing.
//
// yass: parameters@LiveParameter::INPUT[2]#f904c520
// yass: parameters@LiveParameter::ERROR[1]#d9b4579e
// yass: parameters@LiveParameter::ERROR[2]#c6ea62be
// yass: parameters@LiveParameter::ERROR[3]#2d94fca7
// yass: parameters@LiveParameter::ERROR[4]#644158f7
// yass: parameters@LiveParameter::ERROR[5]#f856efee
// yass: parameters@LiveParameter::ERROR[6]#58b3834c
// yass: settings@AppSettings::ERROR[7]#1e9d4e2d
// yass: settings@AppSettings::ERROR[1]#04c7ec9d
// yass: settings@AppSettings::ERROR[2]#e1bdf929
func TestLiveParamDeclarationErrors(t *testing.T) {
	serve := funcName(lvServe)
	cases := []struct {
		name    string
		fns     []any
		setting string // a DefineSetting key declared first
		want    string
	}{
		{"type", []any{lvServe, lvConflictType}, "",
			`venom: live parameter "workers" of ` + funcName(lvConflictType) + `: type differs from its declaration by ` + serve},
		{"default", []any{lvServe, lvConflictDefault}, "",
			`venom: live parameter "workers" of ` + funcName(lvConflictDefault) + `: default differs from its declaration by ` + serve},
		{"description", []any{lvServe, lvConflictDesc}, "",
			`venom: live parameter "workers" of ` + funcName(lvConflictDesc) + `: description differs from its declaration by ` + serve},
		{"secret", []any{lvServe, lvConflictSecret}, "",
			`venom: live parameter "workers" of ` + funcName(lvConflictSecret) + `: secret differs from its declaration by ` + serve},
		{"plain", []any{lvServe, lvPlainWorkers}, "",
			`venom: flag "workers" is a live parameter of ` + serve + ` and a plain parameter of ` + funcName(lvPlainWorkers) + `: one declaration per name`},
		{"plain first", []any{lvPlainWorkers, lvServe}, "",
			`venom: flag "workers" is a live parameter of ` + serve + ` and a plain parameter of ` + funcName(lvPlainWorkers) + `: one declaration per name`},
		{"NewSetting key", []any{lvServe}, "workers",
			`venom: live parameter "workers" of ` + serve + ` collides with setting "workers": one declaration per name`},
		{"key prefix", []any{lvServe}, "workers.max",
			`venom: live parameter "workers" of ` + serve + `: setting "workers" overlaps setting "workers.max": one key is a prefix of the other`},
		{"env suffix", []any{lvMax}, "max_workers",
			`venom: live parameter "max-workers" of ` + funcName(lvMax) + `: settings "max-workers" and "max_workers" share environment suffix "MAX_WORKERS"`},
		{"unsupported type", []any{lvBadType}, "",
			`venom: live parameter "odd" of ` + funcName(lvBadType) + `: unsupported type "map[string]int"`},
		{"later name check", []any{lvServe}, "port",
			`venom: setting "port" collides with flag "port"`},
		{"plain flag env", []any{lvMax, lvMaxPlain}, "",
			`venom: setting "max-workers" and flag "max_workers" share environment variable "MYAPP_MAX_WORKERS"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reg := NewSettings()
			if tc.setting != "" {
				DefineSetting(reg, tc.setting, SettingSpec[int]{})
			}
			_, _, err := lvApp(t, reg).Build(tc.fns...)
			if err == nil || err.Error() != tc.want {
				t.Fatalf("err = %v\nwant  %s", err, tc.want)
			}
			if reg.Err() != err {
				t.Errorf("Err() = %v, want the preparation error", reg.Err())
			}
			for _, in := range reg.List() {
				if in.Key != tc.setting {
					t.Errorf("setting %q declared by a failed preparation", in.Key)
				}
			}
		})
	}
}

// TestLiveParamPrepareTwice: preparing again, or a second App over the same
// registry, reuses the setting; NewSetting of the same key then panics.
//
// yass: parameters@LiveParameter::RETURN[6]#5f555647
// yass: parameters@LiveParameter::ERROR[10]#7f571fd3
func TestLiveParamPrepareTwice(t *testing.T) {
	reg := NewSettings()
	app := lvApp(t, reg)
	for i := 0; i < 2; i++ {
		if _, _, err := app.Build(lvServe, lvOther); err != nil {
			t.Fatalf("Build %d: %v", i, err)
		}
	}
	root, _, err := lvApp(t, reg, WithName("other")).Build(lvOther)
	if err != nil {
		t.Fatalf("second App: %v", err)
	}
	if n := len(reg.List()); n != 1 {
		t.Errorf("List has %d settings, want 1", n)
	}
	if err := lvDispatchRoot(root, "lv-other"); err != nil {
		t.Fatal(err)
	}
	if lvGot.workers == nil || lvGot.workers.Key() != "workers" {
		t.Fatal("no handle")
	}
	defer func() {
		r := recover()
		if r != `venom: setting "workers" already declared` {
			t.Errorf("panic = %v, want duplicate_key", r)
		}
	}()
	DefineSetting(reg, "workers", SettingSpec[int]{})
}

// TestLiveParamSecret: a secret live parameter is redacted in List while
// the function sees the real value.
//
// yass: parameters@LiveParameter::INPUT[3]#ed680d62
func TestLiveParamSecret(t *testing.T) {
	f := newFakeSource()
	f.vals["myapp.token"] = "s3cret"
	reg := NewSettings()
	if err := lvRun(t, lvApp(t, reg, WithSource(f)), "lv-need"); err != nil {
		t.Fatal(err)
	}
	if got := lvGot.token.Get(); got != "s3cret" {
		t.Errorf("Get = %q, want the real value", got)
	}
	for _, in := range reg.List() {
		if in.Key == "token" && (in.Value != redactionMarker || !in.Secret) {
			t.Errorf("token listed as %+v, want redacted", in)
		}
	}
}

// TestPlainParamSecret: a secret plain parameter's rejected source value is
// redacted in the warning, and its default is redacted in help, while the
// function receives the real values.
//
// yass: parameters@ParameterSource::ERROR[5]#3793b900
// yass: parameters@FlagParameter::SIDE-EFFECT[3]#06b174bf
// yass: parameters@FlagParameter::SIDE-EFFECT[4]#e52a5ada
func TestPlainParamSecret(t *testing.T) {
	f := newFakeSource()
	f.vals["myapp.pin"] = "s3cret-pin"
	logger, buf, mu := captureLogger()
	root, _, err := lvApp(t, NewSettings(), WithSource(f), WithLogger(logger)).Build(lvSecret)
	if err != nil {
		t.Fatal(err)
	}
	if err := lvDispatchRoot(root, "lv-secret"); err != nil {
		t.Fatal(err)
	}
	if lvGot.password != "hunter2" {
		t.Errorf("password = %q, want the real default", lvGot.password)
	}
	mu.Lock()
	out := buf.String()
	mu.Unlock()
	if !strings.Contains(out, "flag=pin") || strings.Contains(out, "s3cret") || !strings.Contains(out, redactionMarker) ||
		!strings.Contains(out, `error="invalid value for int (redacted)"`) {
		t.Errorf("warning not redacted:\n%s", out)
	}

	var help bytes.Buffer
	root.SetOut(&help)
	root.SetArgs([]string{"lv-secret", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(help.String(), "hunter2") || !strings.Contains(help.String(), redactionMarker) {
		t.Errorf("help shows the secret default:\n%s", help.String())
	}
}

// TestLiveParamRequired: a required live parameter needs its flag or a
// nonzero value from some layer when the command starts.
//
// yass: parameters@RequiredValidation::RETURN[1]#4b228922
// yass: parameters@RequiredValidation::ERROR[1]#4cbc6c6a
func TestLiveParamRequired(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T) []Option
		src   map[string]any
		args  []string
		ok    bool
	}{
		{"nothing", nil, nil, nil, false},
		{"empty source", nil, map[string]any{"myapp.token": ""}, nil, false},
		{"flag", nil, nil, []string{"lv-need", "--token", "x"}, true},
		{"empty flag", nil, nil, []string{"lv-need", "--token", ""}, true},
		{"env", func(t *testing.T) []Option { t.Setenv("MYAPP_TOKEN", "x"); return nil }, nil, nil, true},
		{"source", nil, map[string]any{"myapp.token": "x"}, nil, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeSource()
			for k, v := range tc.src {
				f.vals[k] = v
			}
			var o []Option
			if tc.setup != nil {
				o = tc.setup(t)
			}
			args := tc.args
			if args == nil {
				args = []string{"lv-need"}
			}
			err := lvRun(t, lvApp(t, NewSettings(), append(o, WithSource(f))...), args...)
			if tc.ok && (err != nil || !lvGot.ran) {
				t.Errorf("err = %v, ran = %v; want a run", err, lvGot.ran)
			}
			if !tc.ok && (err == nil || err.Error() != `required flag "token" not set` || lvGot.ran) {
				t.Errorf("err = %v, ran = %v; want the required flag error", err, lvGot.ran)
			}
		})
	}
}

// TestLiveParamNoDispatchLookup: --help makes no Lookup, dispatch looks up
// only plain parameters, and pinning neither subscribes nor loads.
//
// yass: parameters@LiveParameter::INVARIANT[2]#61088eb9
// yass: parameters@LiveParameter::INVARIANT[3]#55a5ea92
// yass: parameters@ParameterSource::INVARIANT[5]#cc6a512a
// yass: parameters@ValueResolution::RETURN[1]#966e68f1
func TestLiveParamNoDispatchLookup(t *testing.T) {
	src := newRecSource(map[string]any{"myapp.workers": 7, "myapp.port": 9090})
	reg := NewSettings()
	root, _, err := lvApp(t, reg, WithSource(src), WithVersion("1.0.0")).Build(lvServe, lvOther)
	if err != nil {
		t.Fatal(err)
	}
	if !src.lookedUp("myapp.workers") {
		t.Error("the settings load did not look up the live parameter")
	}
	for _, args := range [][]string{{"--help"}, {"lv-serve", "--help"}, {"lv-serve", "-h"}, {"--version"}} {
		src.reset()
		if err := lvDispatchRoot(root, args...); err != nil {
			t.Errorf("%v: %v", args, err)
		}
		if got := src.looked(); len(got) > 0 {
			t.Errorf("%v: Lookup called with %v", args, got)
		}
	}
	// cobra keeps -h set on lv-serve, so dispatch from a fresh tree.
	root, _, err = lvApp(t, reg, WithSource(src)).Build(lvServe, lvOther)
	if err != nil {
		t.Fatal(err)
	}
	subs := src.subscribers()
	src.reset()
	if err := lvDispatchRoot(root, "lv-serve", "--workers", "3"); err != nil {
		t.Fatal(err)
	}
	if got := src.looked(); !reflect.DeepEqual(got, []string{"myapp.port"}) {
		t.Errorf("lookups = %v, want only the plain parameter myapp.port", got)
	}
	if lvGot.port != 9090 {
		t.Errorf("port = %d, want 9090", lvGot.port)
	}
	if src.subscribers() != subs {
		t.Errorf("subscribers %d -> %d while pinning", subs, src.subscribers())
	}
}

// TestLiveParamConcurrentGet: Get runs alongside source updates (run with
// -race).
//
// yass: parameters@LiveParameter::INVARIANT[4]#8963f035
func TestLiveParamConcurrentGet(t *testing.T) {
	f := newFakeSource()
	reg := NewSettings()
	if err := lvRun(t, lvApp(t, reg, WithSource(f)), "lv-serve"); err != nil {
		t.Fatal(err)
	}
	w := lvGot.workers
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			f.Set("myapp.workers", i)
		}
	}()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) && w.Get() != 199 {
		_ = w.Info()
	}
	wg.Wait()
	if got := w.Get(); got != 199 {
		t.Errorf("Get = %d, want 199", got)
	}
}

// TestLiveParamOwnNamesNoCollision: a live parameter's flag, environment
// name and source key are its setting's own, so they never collide with it;
// a setting declared in code still gets no flag.
//
// yass: settings@AppSettings::ERROR[1]#04c7ec9d
// yass: settings@AppSettings::ERROR[2]#e1bdf929
// yass: settings@AppSettings::ERROR[4]#f29596d4
// yass: settings@AppSettings::INVARIANT[3]#9892d572
func TestLiveParamOwnNamesNoCollision(t *testing.T) {
	reg := NewSettings()
	DefineSetting(reg, "level", SettingSpec[string]{Default: "info"})
	root, _, err := lvApp(t, reg, WithSource(newFakeSource())).Build(lvServe, lvOther, lvMax)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if err := lvDispatchRoot(root, "lv-serve", "--level", "debug"); err == nil || !strings.Contains(err.Error(), "unknown flag: --level") {
		t.Errorf("err = %v, want unknown flag --level", err)
	}
}

// lvName is an ordinary setting the live value error tests load alongside
// the live parameters.
func lvDeclareName(reg *Settings) *Setting[string] {
	return DefineSetting(reg, "name", SettingSpec[string]{Default: "anon"})
}

// TestLiveValueErrorMasking: a bad environment value for a live parameter
// does not abort the load; the flag of a command that declares it masks
// the error, the same command without the flag fails with it, a command
// that does not declare it runs, and Settings.Err still reports it.
//
// yass: settings@Settings.Load::ERROR[7]#570c3e45
// yass: settings@Settings.Loaded::RETURN[4]#b4e5a83f
// yass: settings@AppSettings::ERROR[13]#bdfeba18
// yass: settings@AppSettings::ERROR[14]#e1199b55
// yass: settings@AppSettings::INVARIANT[1]#13234ad5
// yass: parameters@LiveParameter::ERROR[7]#32d1ffdb
// yass: parameters@LiveParameter::ERROR[8]#8d9289b2
// yass: parameters@LiveParameter::ERROR[9]#58d2115f
func TestLiveValueErrorMasking(t *testing.T) {
	t.Setenv("MYAPP_WORKERS", "many")
	t.Setenv("MYAPP_NAME", "bob")
	f := newFakeSource()
	f.vals["myapp.workers"] = 7
	reg := NewSettings()
	name := lvDeclareName(reg)
	root, _, err := lvApp(t, reg, WithSource(f)).Build(lvServe, lvOther, lvNeed, lvSecret)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	const want = `venom: setting "workers" from env: invalid integer "many"`
	if err := reg.Err(); err == nil || err.Error() != want {
		t.Fatalf("Err = %v, want %q", err, want)
	}
	if !reg.Loaded() {
		t.Error("Loaded = false after a load that applied")
	}
	if name.Get() != "bob" {
		t.Errorf("other setting = %q, want bob: the rest of the load did not apply", name.Get())
	}
	if f.subscribers() != 1 {
		t.Errorf("source subscribers = %d, want 1", f.subscribers())
	}
	for _, in := range reg.List() {
		if in.Key == "workers" && (in.Value != 7 || in.Layer != LayerSource) {
			t.Errorf("workers = %v from %s, want 7 from the source below the rejected value", in.Value, in.Layer)
		}
	}

	// pflag keeps a flag's Changed marker across Execute calls on one
	// tree, so the dispatch with --workers comes last.
	for _, cmd := range []string{"lv-serve", "lv-other"} {
		err := lvDispatchRoot(root, cmd)
		if err == nil || err.Error() != want {
			t.Errorf("%s without the flag: err = %v, want %q", cmd, err, want)
		}
		if lvGot.ran {
			t.Errorf("%s ran despite the recorded error", cmd)
		}
	}

	if err := lvDispatchRoot(root, "lv-secret"); err != nil || !lvGot.ran {
		t.Errorf("lv-secret, which has no live workers parameter: ran=%v err=%v", lvGot.ran, err)
	}

	if err := lvDispatchRoot(root, "lv-serve", "--workers", "4"); err != nil {
		t.Fatalf("lv-serve --workers 4: %v", err)
	}
	if !lvGot.ran || lvGot.workers.Get() != 4 {
		t.Fatalf("ran=%v, want the command to run with 4 workers", lvGot.ran)
	}
	if err := reg.Err(); err == nil || err.Error() != want {
		t.Errorf("Err after dispatch = %v, want %q", err, want)
	}
}

// TestLiveValueErrorKeepsPrevious: on a later load, a live parameter whose
// value is now rejected keeps the value the previous load gave it, while
// the rest of the load applies and Load still returns the error.
//
// yass: settings@Settings.Load::ERROR[5]#e897ddfd
// yass: settings@Settings.Load::ERROR[7]#570c3e45
func TestLiveValueErrorKeepsPrevious(t *testing.T) {
	t.Setenv("MYAPP_WORKERS", "5")
	reg := NewSettings()
	name := lvDeclareName(reg)
	if _, _, err := lvApp(t, reg).Build(lvServe); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MYAPP_WORKERS", "many")
	t.Setenv("MYAPP_NAME", "carol")
	err := reg.Load(opts(t)...)
	if err == nil || !strings.Contains(err.Error(), `setting "workers" from env`) {
		t.Fatalf("Load = %v, want the workers error", err)
	}
	for _, in := range reg.List() {
		if in.Key == "workers" && (in.Value != 5 || in.Layer != LayerEnv) {
			t.Errorf("workers = %v from %s, want the previous 5 from env", in.Value, in.Layer)
		}
	}
	if name.Get() != "carol" {
		t.Errorf("name = %q, want carol", name.Get())
	}
	t.Setenv("MYAPP_WORKERS", "6")
	if err := reg.Load(opts(t)...); err != nil || reg.Err() != nil {
		t.Fatalf("clean reload: %v, Err %v", err, reg.Err())
	}
}

// TestOrdinaryValueErrorUnchanged: when an ordinary setting's value fails,
// the load applies nothing and every command fails with the joined error,
// even one whose live flag is given, as before live value errors existed.
//
// yass: settings@Settings.Load::ERROR[5]#e897ddfd
// yass: settings@Settings.Load::ERROR[8]#62c72482
// yass: settings@AppSettings::ERROR[10]#72350b50
func TestOrdinaryValueErrorUnchanged(t *testing.T) {
	t.Setenv("MYAPP_WORKERS", "many")
	t.Setenv("MYAPP_COUNT", "lots")
	t.Setenv("MYAPP_NAME", "bob")
	f := newFakeSource()
	reg := NewSettings()
	name := lvDeclareName(reg)
	DefineSetting(reg, "count", SettingSpec[int]{})
	root, _, err := lvApp(t, reg, WithSource(f)).Build(lvServe, lvSecret)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	want := `venom: setting "count" from env: invalid integer "lots"` + "\n" +
		`venom: setting "workers" from env: invalid integer "many"`
	if err := reg.Err(); err == nil || err.Error() != want {
		t.Fatalf("Err = %v, want %q", err, want)
	}
	if name.Get() != "anon" || f.subscribers() != 0 {
		t.Errorf("name = %q, subscribers = %d: the failed load applied", name.Get(), f.subscribers())
	}
	for _, args := range [][]string{{"lv-serve", "--workers", "4"}, {"lv-secret"}} {
		err := lvDispatchRoot(root, args...)
		if err == nil || err.Error() != want || lvGot.ran {
			t.Errorf("%v: ran=%v err=%v, want the joined load error", args, lvGot.ran, err)
		}
	}
}

func lvSecretPlain(ctx context.Context, sList []string, sWait time.Duration, sN int) error {
	lvGot.ran = true
	return nil
}

func lvSecretLive(ctx context.Context, lList *Setting[[]string], lWait *Setting[time.Duration], lN *Setting[int]) error {
	lvGot.ran = true
	return nil
}

func init() {
	Register(&FuncMeta{
		FullName:    funcName(lvSecretPlain),
		CommandPath: []string{"lv-secret-plain"},
		Params: []ParamMeta{
			{Name: "sList", Type: "[]string", FlagName: "s-list", Secret: true},
			{Name: "sWait", Type: "time.Duration", FlagName: "s-wait", Secret: true},
			{Name: "sN", Type: "int", FlagName: "s-n", Secret: true},
		},
	})
	Register(&FuncMeta{
		FullName:    funcName(lvSecretLive),
		CommandPath: []string{"lv-secret-live"},
		Params: []ParamMeta{
			{Name: "lList", Type: "[]string", FlagName: "l-list", Secret: true, Live: true},
			{Name: "lWait", Type: "time.Duration", FlagName: "l-wait", Secret: true, Live: true},
			{Name: "lN", Type: "int", FlagName: "l-n", Secret: true, Live: true},
		},
	})
}

// lvSecretValues are rejected values whose conversion errors would carry
// secret text: a list naming one bad element, a duration quoted with its
// escapes, and an int.
var lvSecretValues = map[string]struct {
	raw   any
	typ   string
	leaks []string
}{
	"list": {[]any{"s3cret-a", 98765}, "[]string", []string{"s3cret-a", "98765"}},
	"wait": {"pa\"ss\nword", "time.Duration", []string{"pa", "ss", "word"}},
	"n":    {"hunter2", "int", []string{"hunter"}},
}

// checkNoSecret fails when text carries any secret of lvSecretValues, or
// lacks the redacted error of each type.
func checkNoSecret(t *testing.T, where, text string) {
	t.Helper()
	for _, sv := range lvSecretValues {
		for _, leak := range sv.leaks {
			if strings.Contains(text, leak) {
				t.Errorf("%s leaks %q:\n%s", where, leak, text)
			}
		}
		if want := "invalid value for " + sv.typ + " (redacted)"; !strings.Contains(text, want) {
			t.Errorf("%s lacks %q:\n%s", where, want, text)
		}
	}
}

// TestSecretParamConversionErrors: the rejected-source-value warning of a
// secret plain parameter and of a secret live parameter, and the load and
// dispatch errors of a secret live parameter, carry no text of the
// conversion error, only the expected type.
//
// yass: parameters@ParameterSource::ERROR[5]#3793b900
// yass: settings@Settings.Load::ERROR[6]#cc8d6d3a
// yass: settings@SourceUpdate::ERROR[3]#8a23116f
// yass: parameters@LiveParameter::ERROR[7]#32d1ffdb
func TestSecretParamConversionErrors(t *testing.T) {
	t.Run("plain", func(t *testing.T) {
		f := newFakeSource()
		for k, sv := range lvSecretValues {
			f.vals["myapp.s-"+k] = sv.raw
		}
		logger, buf, mu := captureLogger()
		root, _, err := lvApp(t, NewSettings(), WithSource(f), WithLogger(logger)).Build(lvSecretPlain)
		if err != nil {
			t.Fatal(err)
		}
		if err := lvDispatchRoot(root, "lv-secret-plain"); err != nil || !lvGot.ran {
			t.Fatalf("ran=%v err=%v", lvGot.ran, err)
		}
		mu.Lock()
		defer mu.Unlock()
		checkNoSecret(t, "plain warning", buf.String())
	})
	t.Run("live source", func(t *testing.T) {
		f := newFakeSource()
		logger, buf, mu := captureLogger()
		reg := NewSettings()
		if _, _, err := lvApp(t, reg, WithSource(f), WithLogger(logger)).Build(lvSecretLive); err != nil {
			t.Fatal(err)
		}
		for k, sv := range lvSecretValues {
			f.Set("myapp.l-"+k, sv.raw)
		}
		mu.Lock()
		defer mu.Unlock()
		checkNoSecret(t, "live warning", buf.String())
	})
	t.Run("live env", func(t *testing.T) {
		t.Setenv("MYAPP_L_N", "hunter2")
		t.Setenv("MYAPP_L_WAIT", "pa\"ss\\nword")
		t.Setenv("MYAPP_L_LIST", "")
		reg := NewSettings()
		root, _, err := lvApp(t, reg).Build(lvSecretLive)
		if err != nil {
			t.Fatal(err)
		}
		want := `venom: setting "l-n" from env: invalid value for int (redacted)` + "\n" +
			`venom: setting "l-wait" from env: invalid value for time.Duration (redacted)`
		if err := reg.Err(); err == nil || err.Error() != want {
			t.Errorf("Err = %v, want %q", err, want)
		}
		// Dispatch reports in parameter order: l-wait, then l-n.
		wantRun := `venom: setting "l-wait" from env: invalid value for time.Duration (redacted)` + "\n" +
			`venom: setting "l-n" from env: invalid value for int (redacted)`
		if err := lvDispatchRoot(root, "lv-secret-live"); err == nil || err.Error() != wantRun {
			t.Errorf("dispatch err = %v, want %q", err, wantRun)
		}
	})
}

// TestLiveValueErrorFromViperFailsLoad: a WithViper value of a live
// parameter that fails conversion is not one LiveValueErrors applies to, so
// the load applies nothing and every command fails with it.
//
// yass: settings@Settings.Load::ERROR[8]#62c72482
// yass: settings@AppSettings::ERROR[10]#72350b50
func TestLiveValueErrorFromViperFailsLoad(t *testing.T) {
	t.Setenv("MYAPP_NAME", "bob")
	reg := NewSettings()
	name := lvDeclareName(reg)
	root, _, err := lvApp(t, reg, WithViper(func(v *viper.Viper) error {
		v.Set("workers", "many")
		return nil
	})).Build(lvServe, lvOther, lvNeed, lvSecret)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	const want = `venom: setting "workers" from viper: invalid integer "many"`
	if err := reg.Err(); err == nil || err.Error() != want {
		t.Fatalf("Err = %v, want %q", err, want)
	}
	if name.Get() == "bob" {
		t.Error("other setting applied: the load must apply nothing")
	}
	if err := lvDispatchRoot(root, "lv-secret"); err == nil || err.Error() != want || lvGot.ran {
		t.Errorf("lv-secret: ran=%v err=%v, want the load error", lvGot.ran, err)
	}
}

// TestLiveValueErrorLowerCasePrefix: with a lower-case WithEnvPrefix, viper
// reads the upper-cased automatic name; a rejected value found there is an
// environment value, so LiveValueErrors applies: an unrelated command runs
// and a valid flag masks it.
//
// yass: settings@Settings.Load::ERROR[7]#570c3e45
func TestLiveValueErrorLowerCasePrefix(t *testing.T) {
	t.Setenv("CUSTOM_WORKERS", "many")
	reg := NewSettings()
	root, _, err := lvApp(t, reg, WithEnvPrefix("custom")).Build(lvServe, lvOther, lvNeed, lvSecret)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	const want = `venom: setting "workers" from env: invalid integer "many"`
	if err := reg.Err(); err == nil || err.Error() != want {
		t.Fatalf("Err = %v, want %q", err, want)
	}
	if err := lvDispatchRoot(root, "lv-secret"); err != nil || !lvGot.ran {
		t.Errorf("lv-secret: ran=%v err=%v, want it to run", lvGot.ran, err)
	}
	if err := lvDispatchRoot(root, "lv-serve", "--workers", "3"); err != nil || !lvGot.ran || lvGot.workers.Get() != 3 {
		t.Errorf("lv-serve --workers 3: ran=%v err=%v, want it to run with 3", lvGot.ran, err)
	}
}
