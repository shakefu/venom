package venom

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/spf13/viper"
)

// fakeSource is an in-memory Source. Set and Delete notify subscribers
// after releasing the lock, as the Source contract requires.
type fakeSource struct {
	mu   sync.Mutex
	vals map[string]any
	subs map[int]func([]string)
	next int
}

func newFakeSource() *fakeSource {
	return &fakeSource{vals: map[string]any{}, subs: map[int]func([]string){}}
}

func (f *fakeSource) Lookup(key string) (any, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.vals[key]
	return v, ok
}

func (f *fakeSource) OnChange(fn func([]string)) func() {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := f.next
	f.next++
	f.subs[id] = fn
	return func() {
		f.mu.Lock()
		delete(f.subs, id)
		f.mu.Unlock()
	}
}

func (f *fakeSource) notify(keys ...string) {
	f.mu.Lock()
	fns := make([]func([]string), 0, len(f.subs))
	for _, fn := range f.subs {
		fns = append(fns, fn)
	}
	f.mu.Unlock()
	for _, fn := range fns {
		fn(keys)
	}
}

func (f *fakeSource) Set(key string, v any) {
	f.mu.Lock()
	f.vals[key] = v
	f.mu.Unlock()
	f.notify(key)
}

func (f *fakeSource) Delete(key string) {
	f.mu.Lock()
	delete(f.vals, key)
	f.mu.Unlock()
	f.notify(key)
}

func (f *fakeSource) subscribers() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.subs)
}

// writeConfig writes a YAML config file named cfg.yaml into a temp dir and
// returns options pointing Load at it.
func writeConfig(t *testing.T, body string) []Option {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "cfg.yaml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return []Option{WithConfigPaths(dir), WithConfigName("cfg")}
}

// noConfig returns options that point Load at an empty directory.
func noConfig(t *testing.T) []Option {
	return []Option{WithConfigPaths(t.TempDir()), WithConfigName("cfg")}
}

func opts(t *testing.T, extra ...Option) []Option {
	return append([]Option{WithName("myapp")}, append(noConfig(t), extra...)...)
}

// captureLogger returns a logger that records warnings and a counter.
func captureLogger() (*slog.Logger, *bytes.Buffer, *sync.Mutex) {
	var buf bytes.Buffer
	var mu sync.Mutex
	h := slog.NewTextHandler(writerFunc(func(p []byte) (int, error) {
		mu.Lock()
		defer mu.Unlock()
		return buf.Write(p)
	}), &slog.HandlerOptions{Level: slog.LevelWarn})
	return slog.New(h), &buf, &mu
}

type writerFunc func([]byte) (int, error)

func (w writerFunc) Write(p []byte) (int, error) { return w(p) }

// TestSettingDefaultWithoutLoad verifies settings@DefineSetting: a handle
// yields its default with no load and no command, as an embedded library sees it.
func TestSettingDefaultWithoutLoad(t *testing.T) {
	reg := NewSettings()
	mem := DefineSetting(reg, "worker.memory", SettingSpec[int64]{Default: 512})
	if got := mem.Get(); got != 512 {
		t.Fatalf("Get = %d, want 512", got)
	}
	if l := mem.Info().Layer; l != LayerDefault {
		t.Errorf("layer = %q, want default", l)
	}
}

// TestSettingPrecedence verifies settings@SettingPrecedence at each layer:
// env > config > source > default.
func TestSettingPrecedence(t *testing.T) {
	const cfg = "worker:\n  memory: 2048\n"
	cases := []struct {
		name      string
		env       string
		config    bool
		source    any
		want      int64
		wantLayer Layer
	}{
		{"default", "", false, nil, 512, LayerDefault},
		{"source over default", "", false, json.Number("1024"), 1024, LayerSource},
		{"config over source", "", true, json.Number("1024"), 2048, LayerConfig},
		{"env over config", "4096", true, json.Number("1024"), 4096, LayerEnv},
		{"env over source", "4096", false, "1024", 4096, LayerEnv},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.env != "" {
				t.Setenv("MYAPP_WORKER_MEMORY", tc.env)
			}
			reg := NewSettings()
			mem := DefineSetting(reg, "worker.memory", SettingSpec[int64]{Default: 512})
			src := newFakeSource()
			if tc.source != nil {
				src.vals["myapp.worker.memory"] = tc.source
			}
			o := []Option{WithName("myapp"), WithSource(src)}
			if tc.config {
				o = append(o, writeConfig(t, cfg)...)
			} else {
				o = append(o, noConfig(t)...)
			}
			if err := reg.Load(o...); err != nil {
				t.Fatalf("Load: %v", err)
			}
			if got := mem.Get(); got != tc.want {
				t.Errorf("Get = %d, want %d", got, tc.want)
			}
			if l := mem.Info().Layer; l != tc.wantLayer {
				t.Errorf("layer = %q, want %q", l, tc.wantLayer)
			}
		})
	}
}

// TestSettingLiveUpdate verifies settings@SourceUpdate: Get reflects a
// source change without a reload.
func TestSettingLiveUpdate(t *testing.T) {
	reg := NewSettings()
	mode := DefineSetting(reg, "mode", SettingSpec[string]{Default: "host"})
	src := newFakeSource()
	if err := reg.Load(opts(t, WithSource(src))...); err != nil {
		t.Fatal(err)
	}
	src.Set("myapp.mode", "worker")
	if got := mode.Get(); got != "worker" {
		t.Fatalf("Get = %q, want worker", got)
	}
	src.Set("myapp.mode", "host")
	if got := mode.Get(); got != "host" {
		t.Fatalf("Get = %q, want host", got)
	}
}

// TestSettingSourceDeletionFallsBack verifies settings@SourceUpdate: a key
// dropped from the source falls back to the default.
func TestSettingSourceDeletionFallsBack(t *testing.T) {
	reg := NewSettings()
	d := DefineSetting(reg, "poll.interval", SettingSpec[time.Duration]{Default: time.Second})
	src := newFakeSource()
	src.vals["myapp.poll.interval"] = "5s"
	if err := reg.Load(opts(t, WithSource(src))...); err != nil {
		t.Fatal(err)
	}
	if got := d.Get(); got != 5*time.Second {
		t.Fatalf("Get = %v, want 5s", got)
	}
	src.Delete("myapp.poll.interval")
	if got := d.Get(); got != time.Second {
		t.Fatalf("after delete Get = %v, want 1s", got)
	}
	if l := d.Info().Layer; l != LayerDefault {
		t.Errorf("layer = %q, want default", l)
	}
}

// TestSettingBadSourceValueKeepsLastGood verifies settings@SourceUpdate::ERROR:
// a rejected source value keeps the last good value and warns once per
// (key, value) until the key resolves cleanly again.
func TestSettingBadSourceValueKeepsLastGood(t *testing.T) {
	reg := NewSettings()
	mode := DefineSetting(reg, "mode", SettingSpec[string]{
		Default:  "host",
		Validate: OneOf("host", "worker"),
	})
	src := newFakeSource()
	logger, buf, mu := captureLogger()
	if err := reg.Load(opts(t, WithSource(src), WithLogger(logger))...); err != nil {
		t.Fatal(err)
	}
	warnings := func() int {
		mu.Lock()
		defer mu.Unlock()
		return strings.Count(buf.String(), "level=WARN")
	}

	src.Set("myapp.mode", "worker")
	src.Set("myapp.mode", "bogus")
	src.Set("myapp.mode", "bogus")
	src.notify("myapp.mode")
	if got := mode.Get(); got != "worker" {
		t.Fatalf("Get = %q, want last good worker", got)
	}
	if l := mode.Info().Layer; l != LayerSource {
		t.Errorf("layer = %q, want source", l)
	}
	if n := warnings(); n != 1 {
		t.Fatalf("warnings = %d, want 1:\n%s", n, buf.String())
	}
	src.Set("myapp.mode", "other")
	if n := warnings(); n != 2 {
		t.Fatalf("warnings after a different bad value = %d, want 2", n)
	}
	src.Set("myapp.mode", "host")
	src.Set("myapp.mode", "bogus")
	if n := warnings(); n != 3 {
		t.Fatalf("warnings after recovery and repeat = %d, want 3", n)
	}
	if got := mode.Get(); got != "host" {
		t.Fatalf("Get = %q, want host", got)
	}
	mu.Lock()
	out := buf.String()
	mu.Unlock()
	for _, want := range []string{"setting=mode", "source_key=myapp.mode", "value=bogus"} {
		if !strings.Contains(out, want) {
			t.Errorf("warning missing %q:\n%s", want, out)
		}
	}
}

// TestSettingBadSourceValueAtLoadIsNotAnError verifies a rejected source
// value during Load keeps the default rather than failing the load.
func TestSettingBadSourceValueAtLoadIsNotAnError(t *testing.T) {
	reg := NewSettings()
	n := DefineSetting(reg, "n", SettingSpec[int]{Default: 3})
	src := newFakeSource()
	src.vals["myapp.n"] = "three"
	logger, _, _ := captureLogger()
	if err := reg.Load(opts(t, WithSource(src), WithLogger(logger))...); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := n.Get(); got != 3 {
		t.Fatalf("Get = %d, want 3", got)
	}
}

// TestSettingConcurrentGetDuringUpdates verifies settings@Setting.Get is safe
// for concurrent use while the source updates; run with -race.
func TestSettingConcurrentGetDuringUpdates(t *testing.T) {
	reg := NewSettings()
	n := DefineSetting(reg, "n", SettingSpec[int64]{Default: 0})
	tags := DefineSetting(reg, "tags", SettingSpec[[]string]{})
	src := newFakeSource()
	if err := reg.Load(opts(t, WithSource(src))...); err != nil {
		t.Fatal(err)
	}
	var changes atomic.Int64
	defer n.OnChange(func(old, new int64) { changes.Add(1) })()

	stop := make(chan struct{})
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					if v := n.Get(); v < 0 || v > 1000 {
						t.Errorf("Get = %d out of range", v)
						return
					}
					_ = tags.Get()
					_ = reg.List()
				}
			}
		}()
	}
	var writers sync.WaitGroup
	for w := range 4 {
		writers.Add(1)
		go func() {
			defer writers.Done()
			for i := range 250 {
				src.Set("myapp.n", json.Number(fmt.Sprint(i)))
				src.Set("myapp.tags", fmt.Sprintf("a,%d", w))
				if i%50 == 0 {
					src.Delete("myapp.n")
				}
			}
		}()
	}
	writers.Wait()
	close(stop)
	wg.Wait()
	if changes.Load() == 0 {
		t.Error("expected OnChange to fire during updates")
	}
}

// TestSettingOnChangeOnlyOnRealChange verifies settings@Setting.OnChange: it
// fires only when the resolved value changes, and cancel unregisters.
func TestSettingOnChangeOnlyOnRealChange(t *testing.T) {
	reg := NewSettings()
	n := DefineSetting(reg, "n", SettingSpec[int]{Default: 1})
	src := newFakeSource()
	if err := reg.Load(opts(t, WithSource(src))...); err != nil {
		t.Fatal(err)
	}
	type change struct{ old, new int }
	var got []change
	cancel := n.OnChange(func(old, new int) { got = append(got, change{old, new}) })

	src.Set("myapp.n", "1") // same value, layer changes default -> source
	src.Set("myapp.n", 2)
	src.Set("myapp.n", "2") // same value again
	src.Set("other.key", 9) // unrelated key
	src.Delete("myapp.n")   // back to default 1
	want := []change{{1, 2}, {2, 1}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("changes = %v, want %v", got, want)
	}
	cancel()
	cancel()
	src.Set("myapp.n", 5)
	if len(got) != 2 {
		t.Fatalf("callback fired after cancel: %v", got)
	}
	if n.Get() != 5 {
		t.Fatalf("Get = %d, want 5", n.Get())
	}
}

// TestSettingOnChangeMayCallRegistry verifies a callback can call List and
// Check without deadlocking.
func TestSettingOnChangeMayCallRegistry(t *testing.T) {
	reg := NewSettings()
	n := DefineSetting(reg, "n", SettingSpec[int]{Default: 1})
	src := newFakeSource()
	if err := reg.Load(opts(t, WithSource(src))...); err != nil {
		t.Fatal(err)
	}
	var seen any
	n.OnChange(func(old, new int) {
		seen = reg.List()[0].Value
		_ = reg.Check("n", 3)
		_ = n.Info()
	})
	src.Set("myapp.n", 7)
	if seen != 7 {
		t.Fatalf("List inside callback saw %v, want 7", seen)
	}
}

// TestSettingEnvPinnedIgnoresSource verifies settings@SourceUpdate: an
// env-pinned setting neither changes nor fires when the source changes.
func TestSettingEnvPinnedIgnoresSource(t *testing.T) {
	t.Setenv("MYAPP_MODE", "worker")
	reg := NewSettings()
	mode := DefineSetting(reg, "mode", SettingSpec[string]{Default: "host"})
	src := newFakeSource()
	if err := reg.Load(opts(t, WithSource(src))...); err != nil {
		t.Fatal(err)
	}
	fired := false
	mode.OnChange(func(old, new string) { fired = true })
	src.Set("myapp.mode", "host")
	src.Set("myapp.mode", "other")
	src.Delete("myapp.mode")
	if got := mode.Get(); got != "worker" {
		t.Fatalf("Get = %q, want worker", got)
	}
	if fired {
		t.Error("OnChange fired for an env-pinned setting")
	}
}

// TestSettingLoadErrorForBadEnv verifies settings@Settings.Load::ERROR: a bad
// env value fails the load and changes nothing.
func TestSettingLoadErrorForBadEnv(t *testing.T) {
	reg := NewSettings()
	n := DefineSetting(reg, "worker.count", SettingSpec[int]{Default: 2})
	src := newFakeSource()
	src.vals["myapp.worker.count"] = 4
	if err := reg.Load(opts(t, WithSource(src))...); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MYAPP_WORKER_COUNT", "lots")
	src2 := newFakeSource()
	err := reg.Load(opts(t, WithSource(src2))...)
	if err == nil {
		t.Fatal("Load accepted a bad env value")
	}
	for _, want := range []string{`"worker.count"`, "env", "lots"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q missing %q", err, want)
		}
	}
	if got := n.Get(); got != 4 {
		t.Errorf("Get = %d after failed load, want unchanged 4", got)
	}
	if src2.subscribers() != 0 {
		t.Error("failed load subscribed to the new source")
	}
	if src.subscribers() != 1 {
		t.Error("failed load cancelled the previous source")
	}
}

// TestSettingLoadErrorForBadConfig verifies a bad config-file value fails
// the load, and errors for several settings are joined.
func TestSettingLoadErrorForBadConfig(t *testing.T) {
	reg := NewSettings()
	DefineSetting(reg, "a", SettingSpec[int]{})
	DefineSetting(reg, "b", SettingSpec[time.Duration]{})
	err := reg.Load(append([]Option{WithName("myapp")}, writeConfig(t, "a: x\nb: 5\n")...)...)
	if err == nil {
		t.Fatal("Load accepted bad config values")
	}
	if !strings.Contains(err.Error(), `"a" from config`) || !strings.Contains(err.Error(), `"b" from config`) {
		t.Errorf("error %q should name both settings", err)
	}
}

// TestSettingCheck verifies settings@Settings.Check: it validates without
// applying, by setting key or source key.
func TestSettingCheck(t *testing.T) {
	reg := NewSettings()
	mode := DefineSetting(reg, "mode", SettingSpec[string]{Default: "host", Validate: OneOf("host", "worker")})
	n := DefineSetting(reg, "n", SettingSpec[int]{Default: 1})
	src := newFakeSource()
	if err := reg.Load(opts(t, WithSource(src))...); err != nil {
		t.Fatal(err)
	}
	fired := false
	mode.OnChange(func(string, string) { fired = true })

	if err := reg.Check("mode", "worker"); err != nil {
		t.Errorf("Check(worker) = %v", err)
	}
	if err := reg.Check("myapp.mode", "worker"); err != nil {
		t.Errorf("Check by source key = %v", err)
	}
	if err := reg.Check("mode", "bogus"); err == nil || !strings.Contains(err.Error(), `"mode"`) {
		t.Errorf("Check(bogus) = %v, want validation error naming mode", err)
	}
	if err := reg.Check("n", "x"); err == nil {
		t.Error("Check(n, x) accepted a non-integer")
	}
	if err := n.Check(json.Number("12")); err != nil {
		t.Errorf("Setting.Check = %v", err)
	}
	if err := reg.Check("nope", 1); !errors.Is(err, ErrUnknownSetting) {
		t.Errorf("Check(unknown) = %v, want ErrUnknownSetting", err)
	}
	if mode.Get() != "host" || fired {
		t.Error("Check changed state")
	}
}

// TestSettingDeclarationPanics verifies settings@DefineSetting::ERROR.
func TestSettingDeclarationPanics(t *testing.T) {
	type custom struct{ x int }
	cases := []struct {
		name string
		fn   func(reg *Settings)
		want string
	}{
		{"invalid key", func(r *Settings) { DefineSetting(r, "Worker.Memory", SettingSpec[int]{}) }, `invalid setting key "Worker.Memory"`},
		{"empty segment", func(r *Settings) { DefineSetting(r, "a..b", SettingSpec[int]{}) }, "invalid setting key"},
		{"duplicate", func(r *Settings) {
			DefineSetting(r, "a.b", SettingSpec[int]{})
			DefineSetting(r, "a.b", SettingSpec[string]{})
		}, `setting "a.b" already declared`},
		{"prefix", func(r *Settings) {
			DefineSetting(r, "worker", SettingSpec[int]{})
			DefineSetting(r, "worker.memory", SettingSpec[int]{})
		}, "one key is a prefix of the other"},
		{"env collision", func(r *Settings) {
			DefineSetting(r, "worker.memory", SettingSpec[int]{})
			DefineSetting(r, "worker-memory", SettingSpec[int]{})
		}, `share environment suffix "WORKER_MEMORY"`},
		{"unsupported type", func(r *Settings) { DefineSetting(r, "c", SettingSpec[custom]{}) }, "needs a Parse function"},
		{"invalid default", func(r *Settings) {
			DefineSetting(r, "m", SettingSpec[string]{Default: "x", Validate: OneOf("a")})
		}, "invalid default"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				r := recover()
				if r == nil {
					t.Fatal("expected panic")
				}
				if !strings.Contains(fmt.Sprint(r), tc.want) {
					t.Errorf("panic %q, want %q", r, tc.want)
				}
			}()
			tc.fn(NewSettings())
		})
	}
	// A custom type with Parse is accepted.
	DefineSetting(NewSettings(), "c", SettingSpec[custom]{Parse: func(any) (custom, error) { return custom{}, nil }})
}

func settingsCollisionCmd(ctx context.Context, port int, workerMemory int) error { return nil }

// TestSettingFlagCollision verifies settings@AppSettings::ERROR: setting keys
// that collide with flag keys or flag env names fail Build.
func TestSettingFlagCollision(t *testing.T) {
	Register(&FuncMeta{
		FullName:    funcName(settingsCollisionCmd),
		CommandPath: []string{"collide"},
		Params: []ParamMeta{
			{Name: "port", Type: "int", FlagName: "port"},
			{Name: "workerMemory", Type: "int", FlagName: "worker-memory"},
		},
	})
	cases := []struct{ key, want string }{
		{"port", `setting "port" collides with flag "port"`},
		{"port.max", `setting "port.max" collides with flag "port"`},
		{"worker.memory", `setting "worker.memory" and flag "worker-memory" share environment variable "MYAPP_WORKER_MEMORY"`},
	}
	for _, tc := range cases {
		t.Run(tc.key, func(t *testing.T) {
			reg := NewSettings()
			DefineSetting(reg, tc.key, SettingSpec[int]{})
			root, v, err := New(append(opts(t), WithSettings(reg))...).Build(settingsCollisionCmd)
			if err == nil || err.Error() != "venom: "+tc.want {
				t.Fatalf("Build error = %v, want %q", err, tc.want)
			}
			if root != nil || v != nil {
				t.Error("Build returned artifacts with an error")
			}
		})
	}
	reg := NewSettings()
	DefineSetting(reg, "worker.threads", SettingSpec[int]{})
	if _, _, err := New(append(opts(t), WithSettings(reg))...).Build(settingsCollisionCmd); err != nil {
		t.Fatalf("non-colliding setting: %v", err)
	}
}

// TestAppBuildLoadsSettings verifies settings@AppSettings: Build loads the
// registry from the App's viper instance, after WithViper extensions, and
// attaches the source.
func TestAppBuildLoadsSettings(t *testing.T) {
	reg := NewSettings()
	mem := DefineSetting(reg, "worker.memory", SettingSpec[string]{Default: "512MiB"})
	extra := DefineSetting(reg, "extra.flag", SettingSpec[bool]{})
	mode := DefineSetting(reg, "mode", SettingSpec[string]{Default: "host"})
	t.Setenv("MY_APP_WORKER_MEMORY", "1GiB")
	src := newFakeSource()
	app := New(WithName("my-app"), WithConfigPaths(t.TempDir()), WithSettings(reg), WithSource(src),
		WithViper(func(v *viper.Viper) error {
			v.Set("extra.flag", true)
			return nil
		}))
	if _, _, err := app.Build(); err != nil {
		t.Fatal(err)
	}
	if got := mem.Get(); got != "1GiB" {
		t.Errorf("worker.memory = %q, want env 1GiB", got)
	}
	if !extra.Get() || extra.Info().Layer != LayerViper {
		t.Errorf("extra.flag = %v (%s), want true from viper", extra.Get(), extra.Info().Layer)
	}
	src.Set("my-app.mode", "worker")
	if got := mode.Get(); got != "worker" {
		t.Errorf("mode = %q, want worker from source", got)
	}

	// A viper override from an extension outranks env, as viper ranks Set.
	t.Setenv("MY_APP_EXTRA_FLAG", "false")
	if _, _, err := app.Build(); err != nil {
		t.Fatal(err)
	}
	if !extra.Get() || extra.Info().Layer != LayerViper {
		t.Errorf("extra.flag = %v (%s), want true from viper override", extra.Get(), extra.Info().Layer)
	}

}

var settingsRunCalled atomic.Bool

func settingsRunCmd(ctx context.Context) error {
	settingsRunCalled.Store(true)
	return nil
}

// TestAppDefersSettingsLoadError verifies settings@AppSettings: a bad env
// value does not fail Build, help, version or completion; it fails a command
// when it runs, and Settings.Err reports it.
func TestAppDefersSettingsLoadError(t *testing.T) {
	Register(&FuncMeta{FullName: funcName(settingsRunCmd), CommandPath: []string{"settings-run"}})
	reg := NewSettings()
	DefineSetting(reg, "count", SettingSpec[int]{})
	t.Setenv("MY_APP_COUNT", "many")
	app := New(WithName("my-app"), WithVersion("1.2.3"), WithConfigPaths(t.TempDir()), WithSettings(reg))

	run := func(args ...string) error {
		root, _, err := app.Build(settingsRunCmd)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		root.SetOut(io.Discard)
		root.SetErr(io.Discard)
		root.SetArgs(args)
		return root.Execute()
	}
	for _, args := range [][]string{
		{"--help"}, {"settings-run", "--help"}, {"--version"}, {"help"},
		{"completion", "bash"}, {"__complete", ""}, {"__completeNoDesc", "set"}, {},
	} {
		if err := run(args...); err != nil {
			t.Errorf("%v: %v, want no settings error", args, err)
		}
	}
	if err := reg.Err(); err == nil || !strings.Contains(err.Error(), `"count" from env`) {
		t.Errorf("Err() = %v, want deferred env error", err)
	}
	settingsRunCalled.Store(false)
	err := run("settings-run")
	if err == nil || !strings.Contains(err.Error(), `"count" from env`) {
		t.Fatalf("settings-run: %v, want deferred env error", err)
	}
	if settingsRunCalled.Load() {
		t.Error("command ran despite the settings error")
	}

	t.Setenv("MY_APP_COUNT", "3")
	if err := run("settings-run"); err != nil || !settingsRunCalled.Load() {
		t.Fatalf("settings-run with good env: %v, ran=%v", err, settingsRunCalled.Load())
	}
	if reg.Err() != nil {
		t.Errorf("Err() = %v after a good load", reg.Err())
	}
}

// TestSettingNamespaceFixedNames verifies settings@SettingNaming: a
// namespaced setting has the same names under every App, including one
// named after the namespace.
func TestSettingNamespaceFixedNames(t *testing.T) {
	reg := NewSettings()
	mem := DefineSetting(reg, "worker.memory", SettingSpec[int64]{Namespace: "foo", Default: 1})
	if mem.Key() != "foo.worker.memory" {
		t.Fatalf("Key = %q", mem.Key())
	}
	loads := [][]Option{
		{WithName("bar")},
		{WithName("baz"), WithEnvPrefix("CUSTOM"), WithSourcePrefix("elsewhere")},
		{WithName("foo")},
		{WithName("foo"), WithSourcePrefix("")},
	}
	for _, o := range loads {
		src := newFakeSource()
		src.vals["foo.worker.memory"] = json.Number("7")
		if err := reg.Load(append(append(o, noConfig(t)...), WithSource(src))...); err != nil {
			t.Fatal(err)
		}
		info := mem.Info()
		if info.Env != "FOO_WORKER_MEMORY" || info.SourceKey != "foo.worker.memory" || info.ConfigKey != "foo.worker.memory" {
			t.Errorf("%d options: info = %+v", len(o), info)
		}
		if mem.Get() != 7 || info.Layer != LayerSource {
			t.Errorf("Get = %d (%s), want 7 from source", mem.Get(), info.Layer)
		}
	}

	t.Setenv("FOO_WORKER_MEMORY", "9")
	if err := reg.Load(append([]Option{WithName("bar")}, noConfig(t)...)...); err != nil {
		t.Fatal(err)
	}
	if mem.Get() != 9 {
		t.Errorf("env Get = %d, want 9", mem.Get())
	}
	os.Unsetenv("FOO_WORKER_MEMORY")
	if err := reg.Load(append([]Option{WithName("bar")}, writeConfig(t, "foo:\n  worker:\n    memory: 11\n")...)...); err != nil {
		t.Fatal(err)
	}
	if mem.Get() != 11 || mem.Info().Layer != LayerConfig {
		t.Errorf("config Get = %d (%s), want 11 from config", mem.Get(), mem.Info().Layer)
	}
	if err := reg.Check("foo.worker.memory", "12"); err != nil {
		t.Errorf("Check(full key) = %v", err)
	}
	if err := reg.Check("worker.memory", "12"); !errors.Is(err, ErrUnknownSetting) {
		t.Errorf("Check(bare key) = %v, want ErrUnknownSetting", err)
	}
	if l := reg.List(); len(l) != 1 || l[0].Key != "foo.worker.memory" {
		t.Errorf("List = %+v", l)
	}
}

// TestSettingNamespaceCollisions verifies the combined collision rules of
// settings@DefineSetting and settings@Settings.Load.
func TestSettingNamespaceCollisions(t *testing.T) {
	// App-relative and namespaced settings collide only under an App whose
	// name makes their names equal.
	reg := NewSettings()
	DefineSetting(reg, "worker.memory", SettingSpec[int]{})
	DefineSetting(reg, "worker.memory", SettingSpec[int]{Namespace: "foo"})
	if err := reg.Load(append([]Option{WithName("bar")}, noConfig(t)...)...); err != nil {
		t.Fatalf("under bar: %v", err)
	}
	err := reg.Load(append([]Option{WithName("foo")}, noConfig(t)...)...)
	want := `venom: settings "foo.worker.memory" and "worker.memory" share environment variable "FOO_WORKER_MEMORY"`
	if err == nil || err.Error() != want {
		t.Fatalf("under foo: %v, want %q", err, want)
	}
	if reg.Err() == nil {
		t.Error("Err() did not record the collision")
	}
	// Under Build the collision fails preparation.
	if _, _, err := New(WithName("foo"), WithConfigPaths(t.TempDir()), WithSettings(reg)).Build(); err == nil || err.Error() != want {
		t.Fatalf("Build under foo: %v", err)
	}

	// Source keys alone can collide too.
	reg = NewSettings()
	DefineSetting(reg, "x", SettingSpec[int]{})
	DefineSetting(reg, "y", SettingSpec[int]{SourceKey: "x"})
	if err := reg.Load(append([]Option{WithName("app"), WithSourcePrefix("")}, noConfig(t)...)...); err == nil ||
		err.Error() != `venom: settings "x" and "y" share source key "x"` {
		t.Fatalf("source collision: %v", err)
	}

	panics := []struct {
		name string
		fn   func(r *Settings)
		want string
	}{
		{"invalid namespace", func(r *Settings) { DefineSetting(r, "a", SettingSpec[int]{Namespace: "Foo"}) }, `invalid namespace "Foo"`},
		{"full key duplicate", func(r *Settings) {
			DefineSetting(r, "foo.a", SettingSpec[int]{})
			DefineSetting(r, "a", SettingSpec[int]{Namespace: "foo"})
		}, `setting "foo.a" already declared`},
		{"namespaced env", func(r *Settings) {
			DefineSetting(r, "x.y", SettingSpec[int]{Namespace: "lib"})
			DefineSetting(r, "x-y", SettingSpec[int]{Namespace: "lib"})
		}, `share environment suffix "LIB_X_Y"`},
		{"fixed source", func(r *Settings) {
			DefineSetting(r, "a", SettingSpec[int]{Namespace: "lib", SourceKey: "k"})
			DefineSetting(r, "b", SettingSpec[int]{SourceKey: "k"})
		}, `share source key "k"`},
		{"namespace source", func(r *Settings) {
			DefineSetting(r, "a", SettingSpec[int]{Namespace: "lib"})
			DefineSetting(r, "b", SettingSpec[int]{SourceKey: "lib.a"})
		}, `share source key "lib.a"`},
	}
	for _, tc := range panics {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				if r := recover(); r == nil || !strings.Contains(fmt.Sprint(r), tc.want) {
					t.Errorf("panic %v, want %q", r, tc.want)
				}
			}()
			tc.fn(NewSettings())
		})
	}
}

// TestSettingNaming verifies settings@SettingNaming: env names, source key
// derivation and overrides.
func TestSettingNaming(t *testing.T) {
	reg := NewSettings()
	a := DefineSetting(reg, "worker.max-memory", SettingSpec[int]{})
	b := DefineSetting(reg, "pinned", SettingSpec[int]{SourceKey: "global.pinned"})
	if err := reg.Load(opts(t)...); err != nil {
		t.Fatal(err)
	}
	ia := a.Info()
	if ia.Env != "MYAPP_WORKER_MAX_MEMORY" || ia.SourceKey != "myapp.worker.max-memory" || ia.ConfigKey != "worker.max-memory" || ia.Type != "int" {
		t.Errorf("info = %+v", ia)
	}
	if b.Info().SourceKey != "global.pinned" {
		t.Errorf("override source key = %q", b.Info().SourceKey)
	}
	if err := reg.Load(opts(t, WithSourcePrefix("svc"), WithEnvPrefix("CUSTOM"))...); err != nil {
		t.Fatal(err)
	}
	if got := a.Info(); got.SourceKey != "svc.worker.max-memory" || got.Env != "CUSTOM_WORKER_MAX_MEMORY" {
		t.Errorf("prefixed info = %+v", got)
	}
	if err := reg.Load(opts(t, WithSourcePrefix(""))...); err != nil {
		t.Fatal(err)
	}
	if got := a.Info().SourceKey; got != "worker.max-memory" {
		t.Errorf("empty prefix source key = %q", got)
	}
	t.Setenv("MYAPP_WORKER_MAX_MEMORY", "7")
	if err := reg.Load(opts(t)...); err != nil {
		t.Fatal(err)
	}
	if a.Get() != 7 {
		t.Errorf("env value = %d, want 7", a.Get())
	}
	list := reg.List()
	if len(list) != 2 || list[0].Key != "pinned" || list[1].Key != "worker.max-memory" || list[1].Layer != LayerEnv {
		t.Errorf("List = %+v", list)
	}
}

// TestSettingAllowEmptyEnv verifies settings@SettingsOptions WithAllowEmptyEnv.
func TestSettingAllowEmptyEnv(t *testing.T) {
	t.Setenv("MYAPP_NAME", "")
	reg := NewSettings()
	name := DefineSetting(reg, "name", SettingSpec[string]{Default: "dflt"})
	if err := reg.Load(opts(t)...); err != nil {
		t.Fatal(err)
	}
	if name.Get() != "dflt" {
		t.Errorf("empty env without opt-in: Get = %q, want dflt", name.Get())
	}
	if err := reg.Load(opts(t, WithAllowEmptyEnv(true))...); err != nil {
		t.Fatal(err)
	}
	if name.Get() != "" || name.Info().Layer != LayerEnv {
		t.Errorf("empty env with opt-in: Get = %q (%s), want empty from env", name.Get(), name.Info().Layer)
	}
}

// TestSettingDetach verifies settings@Settings.Detach.
func TestSettingDetach(t *testing.T) {
	reg := NewSettings()
	n := DefineSetting(reg, "n", SettingSpec[int]{Default: 1})
	src := newFakeSource()
	src.vals["myapp.n"] = 2
	if err := reg.Load(opts(t, WithSource(src))...); err != nil {
		t.Fatal(err)
	}
	reg.Detach()
	if n.Get() != 1 || src.subscribers() != 0 {
		t.Fatalf("after Detach Get = %d, subscribers = %d", n.Get(), src.subscribers())
	}
	src.Set("myapp.n", 3)
	if n.Get() != 1 {
		t.Error("detached registry followed the source")
	}
	NewSettings().Detach()
}

// TestSettingReloadReplacesSubscription verifies a second Load cancels the
// first subscription.
func TestSettingReloadReplacesSubscription(t *testing.T) {
	reg := NewSettings()
	n := DefineSetting(reg, "n", SettingSpec[int]{})
	a, b := newFakeSource(), newFakeSource()
	if err := reg.Load(opts(t, WithSource(a))...); err != nil {
		t.Fatal(err)
	}
	if err := reg.Load(opts(t, WithSource(b))...); err != nil {
		t.Fatal(err)
	}
	if a.subscribers() != 0 || b.subscribers() != 1 {
		t.Fatalf("subscribers a=%d b=%d", a.subscribers(), b.subscribers())
	}
	a.Set("myapp.n", 5)
	if n.Get() != 0 {
		t.Error("old source still applies")
	}
}

// TestSettingDefinedAfterLoad verifies a setting declared after a load
// resolves from the attached source.
//
// yass: settings@Source::INVARIANT[4]#23472bde
func TestSettingDefinedAfterLoad(t *testing.T) {
	reg := NewSettings()
	src := newFakeSource()
	src.vals["myapp.late"] = "yes"
	if err := reg.Load(opts(t, WithSource(src))...); err != nil {
		t.Fatal(err)
	}
	late := DefineSetting(reg, "late", SettingSpec[string]{})
	if late.Get() != "yes" {
		t.Fatalf("Get = %q, want yes", late.Get())
	}
	src.Set("myapp.late", "no")
	if late.Get() != "no" {
		t.Fatalf("Get = %q, want no", late.Get())
	}
}

// TestSourceLookupCallSites verifies where Lookup is called from once an App
// with the built-in config command has loaded its registry: never from
// Setting.Get, never for a setting the config command reports, since the
// registry already holds it, only for the plain parameters the report
// resolves, and again for a setting only inside a change notification.
//
// yass: settings@Source::INVARIANT[4]#23472bde
// yass: settings@Source::INVARIANT[5]#cbe2a846
func TestSourceLookupCallSites(t *testing.T) {
	cfgUnsetenv(t, "MYAPP_MODE", "MYAPP_WORKERS")
	reg := NewSettings()
	mode := DefineSetting(reg, "mode", SettingSpec[string]{Default: "drain"})
	src := newRecSource(map[string]any{"myapp.mode": "fast", "myapp.workers": 9})
	root, _, err := New(opts(t, WithSettings(reg), WithSource(src), WithConfigCommand(""))...).Build(psOther)
	if err != nil {
		t.Fatal(err)
	}
	if got := src.looked(); !reflect.DeepEqual(got, []string{"myapp.mode"}) {
		t.Fatalf("the load looked up %v, want the one setting", got)
	}

	src.reset()
	for i := 0; i < 100; i++ {
		if mode.Get() != "fast" {
			t.Fatalf("Get = %q, want fast", mode.Get())
		}
	}
	if got := src.looked(); len(got) > 0 {
		t.Fatalf("Get called Lookup with %v", got)
	}

	run := func(args ...string) string {
		t.Helper()
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetErr(io.Discard)
		root.SetArgs(args)
		if err := root.Execute(); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		return out.String()
	}
	// The report is read beneath its header, which holds t.TempDir paths.
	out := run("config", "list")
	if got := src.looked(); !reflect.DeepEqual(got, []string{"myapp.workers"}) {
		t.Errorf("config list lookups = %v, want only the plain parameter's key", got)
	}
	if body := cfgBody(t, out); !strings.Contains(body, "fast") || !strings.Contains(body, "source") {
		t.Errorf("config list lacks the setting's source value:\n%s", out)
	}
	src.reset()
	for _, key := range []string{"mode", "myapp.mode"} {
		out := run("config", "get", key)
		if got, _ := cfgField(cfgBody(t, out), "Value"); got != "fast" {
			t.Errorf("config get %s: Value = %q, want fast:\n%s", key, got, out)
		}
	}
	run("config", "check", "mode", "slow")
	if got := src.looked(); len(got) > 0 {
		t.Errorf("config get and check of a setting called Lookup with %v", got)
	}

	// A change notification is a Lookup call site; Get after it is not.
	src.Set("myapp.mode", "slow")
	if got := src.looked(); !reflect.DeepEqual(got, []string{"myapp.mode"}) {
		t.Errorf("the notification looked up %v, want the changed key", got)
	}
	src.reset()
	if mode.Get() != "slow" || len(src.looked()) > 0 {
		t.Errorf("after the notification Get = %q with lookups %v", mode.Get(), src.looked())
	}
}

// TestDefaultSettingsRegistry verifies NewSetting and LoadSettings use the
// package default registry.
//
// The setting is a package variable, as a library would declare it, so the
// test can run more than once per process.
var testDefaultSetting = NewSetting("venomtest.default-registry", SettingSpec[int]{Default: 1})

func TestDefaultSettingsRegistry(t *testing.T) {
	s := testDefaultSetting
	t.Setenv("VTEST_VENOMTEST_DEFAULT_REGISTRY", "9")
	if err := LoadSettings(opts(t, WithName("vtest"))...); err != nil {
		t.Fatal(err)
	}
	if s.Get() != 9 {
		t.Fatalf("Get = %d, want 9", s.Get())
	}
	found := false
	for _, info := range DefaultSettings().List() {
		found = found || info.Key == "venomtest.default-registry"
	}
	if !found {
		t.Error("DefaultSettings().List() lacks the setting")
	}
}

// TestBuiltinConversions verifies settings@BuiltinConversions.
func TestBuiltinConversions(t *testing.T) {
	type tc struct {
		raw  any
		want any
		ok   bool
	}
	run := func(t *testing.T, conv func(any) (any, error), cases []tc) {
		t.Helper()
		for _, c := range cases {
			got, err := conv(c.raw)
			if (err == nil) != c.ok {
				t.Errorf("%T %v: err = %v, want ok=%v", c.raw, c.raw, err, c.ok)
				continue
			}
			if c.ok && !reflect.DeepEqual(got, c.want) {
				t.Errorf("%T %v: got %#v, want %#v", c.raw, c.raw, got, c.want)
			}
		}
	}
	wrap := func(f func(any) (int64, error)) func(any) (any, error) {
		return func(r any) (any, error) { v, err := f(r); return v, err }
	}
	t.Run("int64", func(t *testing.T) {
		run(t, wrap(func(r any) (int64, error) { return convInt(r, 64) }), []tc{
			{"42", int64(42), true}, {" 42 ", int64(42), true}, {json.Number("7"), int64(7), true},
			{3.0, int64(3), true}, {3.5, nil, false}, {"0x10", nil, false}, {json.Number("1e3"), nil, false},
			{uint64(1 << 63), nil, false}, {true, nil, false}, {int32(5), int64(5), true},
		})
	})
	t.Run("int32 range", func(t *testing.T) {
		run(t, wrap(func(r any) (int64, error) { return convInt(r, 32) }), []tc{
			{int64(1 << 40), nil, false}, {"4294967296", nil, false}, {int64(5), int64(5), true},
		})
	})
	t.Run("string", func(t *testing.T) {
		run(t, convString, []tc{{"x", "x", true}, {json.Number("1.5"), "1.5", true}, {true, "true", true}, {[]any{}, nil, false}})
	})
	t.Run("bool", func(t *testing.T) {
		run(t, convBool, []tc{{true, true, true}, {"false", false, true}, {"yes", nil, false}, {1, nil, false}})
	})
	t.Run("float64", func(t *testing.T) {
		run(t, convFloat, []tc{{"1.5", 1.5, true}, {json.Number("2"), 2.0, true}, {3, 3.0, true}, {"x", nil, false}})
	})
	t.Run("duration", func(t *testing.T) {
		run(t, convDuration, []tc{{"30s", 30 * time.Second, true}, {time.Minute, time.Minute, true}, {"30", nil, false}, {30, nil, false}})
	})
	t.Run("strings", func(t *testing.T) {
		run(t, convStrings, []tc{
			{"a, b,,c", []string{"a", "b", "c"}, true}, {"", []string{}, true},
			{[]any{"x", "y"}, []string{"x", "y"}, true}, {[]any{"x", 1}, nil, false}, {1, nil, false},
		})
	})
}

// TestOneOf verifies the OneOf validator helper.
func TestOneOf(t *testing.T) {
	v := OneOf("host", "worker")
	if v("host") != nil || v("worker") != nil {
		t.Error("OneOf rejected an allowed value")
	}
	if err := v("x"); err == nil || !strings.Contains(err.Error(), `"x"`) {
		t.Errorf("OneOf(x) = %v", err)
	}
}

// TestSettingsLoaded verifies settings@Settings.Loaded.
func TestSettingsLoaded(t *testing.T) {
	reg := NewSettings()
	DefineSetting(reg, "n", SettingSpec[int]{})
	if reg.Loaded() {
		t.Fatal("new registry reports loaded")
	}
	t.Setenv("MYAPP_N", "x")
	if err := reg.Load(opts(t)...); err == nil || reg.Loaded() {
		t.Fatalf("failed Load: err=%v loaded=%v, want error and not loaded", err, reg.Loaded())
	}
	t.Setenv("MYAPP_N", "1")
	if err := reg.Load(opts(t)...); err != nil || !reg.Loaded() {
		t.Fatalf("Load: err=%v loaded=%v", err, reg.Loaded())
	}
	reg.Detach()
	t.Setenv("MYAPP_N", "x")
	_ = reg.Load(opts(t)...)
	if !reg.Loaded() {
		t.Error("Loaded reverted after Detach and a failed load")
	}

	// An App's preparation marks the registry loaded even when it defers
	// a bad value.
	app := NewSettings()
	DefineSetting(app, "n", SettingSpec[int]{})
	if _, _, err := New(WithName("myapp"), WithConfigPaths(t.TempDir()), WithSettings(app)).Build(); err != nil {
		t.Fatal(err)
	}
	if !app.Loaded() || app.Err() == nil {
		t.Fatalf("after Build with a bad env: loaded=%v err=%v", app.Loaded(), app.Err())
	}
	src := newFakeSource()
	if err := app.EnsureLoaded(opts(t, WithSource(src))...); err != nil || src.subscribers() != 0 {
		t.Fatalf("EnsureLoaded after App load: err=%v subscribers=%d, want a no-op", err, src.subscribers())
	}
}

// TestSettingsEnsureLoaded verifies settings@Settings.EnsureLoaded: it
// loads once, ignores later calls, and is race-free.
func TestSettingsEnsureLoaded(t *testing.T) {
	reg := NewSettings()
	n := DefineSetting(reg, "n", SettingSpec[int]{})
	t.Setenv("FIRST_N", "1")
	t.Setenv("SECOND_N", "2")
	if err := reg.EnsureLoaded(append(noConfig(t), WithName("first"))...); err != nil {
		t.Fatal(err)
	}
	if err := reg.EnsureLoaded(append(noConfig(t), WithName("second"))...); err != nil {
		t.Fatal(err)
	}
	if n.Get() != 1 || n.Info().Env != "FIRST_N" {
		t.Fatalf("Get = %d env %s, want the first load to stand", n.Get(), n.Info().Env)
	}

	reg = NewSettings()
	DefineSetting(reg, "n", SettingSpec[int]{})
	srcs := make([]*fakeSource, 16)
	var wg sync.WaitGroup
	for i := range srcs {
		srcs[i] = newFakeSource()
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := reg.EnsureLoaded(opts(t, WithSource(srcs[i]))...); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	subscribed := 0
	for _, s := range srcs {
		subscribed += s.subscribers()
	}
	if subscribed != 1 {
		t.Fatalf("%d sources subscribed, want exactly 1", subscribed)
	}
}

// TestSettingOnChangeMayLoad verifies a callback delivered by a load can
// itself call Load without deadlocking.
func TestSettingOnChangeMayLoad(t *testing.T) {
	reg := NewSettings()
	n := DefineSetting(reg, "n", SettingSpec[int]{})
	var calls atomic.Int32
	n.OnChange(func(old, new int) {
		if calls.Add(1) == 1 {
			if err := reg.EnsureLoaded(opts(t)...); err != nil {
				t.Error(err)
			}
			if err := reg.Load(opts(t)...); err != nil {
				t.Error(err)
			}
		}
	})
	t.Setenv("MYAPP_N", "5")
	done := make(chan struct{})
	go func() { _ = reg.Load(opts(t)...); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Load from an OnChange callback deadlocked")
	}
	if n.Get() != 5 {
		t.Errorf("Get = %d, want 5", n.Get())
	}
}

// yass: settings@Settings.Load::ERROR[6]#cc8d6d3a
// yass: settings@Settings.Check::ERROR[4]#8ef7b4cc
// yass: settings@SourceUpdate::ERROR[3]#8a23116f
// TestSettingSecretRedaction verifies settings@SecretRedaction in Info,
// List, the source warning, load errors and Check, and that Get and
// OnChange see real values.
func TestSettingSecretRedaction(t *testing.T) {
	reg := NewSettings()
	token := DefineSetting(reg, "api.token", SettingSpec[string]{
		Secret: true,
		Validate: func(v string) error {
			if strings.HasPrefix(v, "bad") {
				return fmt.Errorf("token %q rejected", v)
			}
			return nil
		},
	})
	pin := DefineSetting(reg, "pin", SettingSpec[int]{Secret: true, Default: 1234})
	src := newFakeSource()
	logger, buf, mu := captureLogger()
	if err := reg.Load(opts(t, WithSource(src), WithLogger(logger))...); err != nil {
		t.Fatal(err)
	}
	if info := token.Info(); info.Value != "" || info.Default != "" || !info.Secret {
		t.Errorf("unset secret should stay visibly empty: %+v", info)
	}
	if info := pin.Info(); info.Default != "****" || info.Value != "****" {
		t.Errorf("pin info = %+v, want redacted", info)
	}
	var seen string
	token.OnChange(func(old, new string) { seen = new })
	src.Set("myapp.api.token", "s3cret-value")
	if token.Get() != "s3cret-value" || seen != "s3cret-value" {
		t.Errorf("Get = %q, OnChange saw %q; want the real value", token.Get(), seen)
	}
	for _, info := range reg.List() {
		if fmt.Sprint(info.Value) == "s3cret-value" || fmt.Sprint(info.Value) == "1234" {
			t.Errorf("List leaked %s = %v", info.Key, info.Value)
		}
	}

	src.Set("myapp.api.token", "bad-s3cret")
	mu.Lock()
	out := buf.String()
	mu.Unlock()
	if strings.Contains(out, "bad-s3cret") || strings.Contains(out, `token "`) || !strings.Contains(out, "invalid value for string (redacted)") {
		t.Errorf("warning leaked or lacks the marker:\n%s", out)
	}
	if err := reg.Check("api.token", "bad-candidate"); err == nil || err.Error() != `venom: setting "api.token": invalid value for string (redacted)` {
		t.Errorf("Check error = %v, want redacted", err)
	}

	t.Setenv("MYAPP_PIN", "hunter2")
	err := reg.Load(opts(t)...)
	if err == nil || err.Error() != `venom: setting "pin" from env: invalid value for int (redacted)` {
		t.Errorf("load error = %v, want redacted", err)
	}
}

// TestSecretConversionErrorText: a secret setting's rejected value never
// reaches an error or warning through the conversion error's text, even
// when the error names one list element, or quotes and escapes the text;
// only the setting, the layer and the expected type remain.
//
// yass: settings@Settings.Load::ERROR[6]#cc8d6d3a
// yass: settings@Settings.Check::ERROR[4]#8ef7b4cc
// yass: settings@SourceUpdate::ERROR[3]#8a23116f
func TestSecretConversionErrorText(t *testing.T) {
	cases := []struct {
		name, typ string
		declare   func(*Settings) func(any) error
		config    string // YAML value of key "k" in the config file
		source    any
		check     any
		secrets   []string
	}{
		{
			name: "list element", typ: "[]string",
			declare: func(r *Settings) func(any) error {
				return DefineSetting(r, "k", SettingSpec[[]string]{Secret: true}).Check
			},
			config: "[\"s3cret-a\", 98765]", source: []any{"s3cret-a", 98765}, check: []any{"s3cret-a", 98765},
			secrets: []string{"s3cret-a", "98765"},
		},
		{
			name: "duration with quotes and escapes", typ: "time.Duration",
			declare: func(r *Settings) func(any) error {
				return DefineSetting(r, "k", SettingSpec[time.Duration]{Secret: true}).Check
			},
			config: "\"pa\\\"ss\\nword\"", source: "pa\"ss\nword", check: "pa\"ss\nword",
			secrets: []string{"pa", "ss", "word"},
		},
		{
			name: "int", typ: "int",
			declare: func(r *Settings) func(any) error {
				return DefineSetting(r, "k", SettingSpec[int]{Secret: true}).Check
			},
			config: "hunter2", source: "hunter2", check: "hunter2",
			secrets: []string{"hunter2", "hunter"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			want := "invalid value for " + tc.typ + " (redacted)"
			leaks := func(where, text string) {
				t.Helper()
				for _, sec := range tc.secrets {
					if strings.Contains(text, sec) {
						t.Errorf("%s leaks %q: %s", where, sec, text)
					}
				}
				if !strings.Contains(text, want) {
					t.Errorf("%s lacks %q: %s", where, want, text)
				}
			}

			reg := NewSettings()
			check := tc.declare(reg)
			err := reg.Load(append([]Option{WithName("myapp")}, writeConfig(t, "k: "+tc.config+"\n")...)...)
			if err == nil {
				t.Fatal("load of a bad config value succeeded")
			}
			if got, w := err.Error(), `venom: setting "k" from config: `+want; got != w {
				t.Errorf("load error = %q, want %q", got, w)
			}
			if err := check(tc.check); err == nil {
				t.Error("Check accepted a bad value")
			} else if got, w := err.Error(), `venom: setting "k": `+want; got != w {
				t.Errorf("Check error = %q, want %q", got, w)
			}
			if err := reg.Check("k", tc.check); err == nil {
				t.Error("Settings.Check accepted a bad value")
			} else {
				leaks("Settings.Check error", err.Error())
			}

			src := newFakeSource()
			logger, buf, mu := captureLogger()
			reg2 := NewSettings()
			tc.declare(reg2)
			if err := reg2.Load(opts(t, WithSource(src), WithLogger(logger))...); err != nil {
				t.Fatal(err)
			}
			src.Set("myapp.k", tc.source)
			mu.Lock()
			out := buf.String()
			mu.Unlock()
			if out == "" {
				t.Fatal("no warning for a bad source value")
			}
			leaks("warning", out)
		})
	}
}
