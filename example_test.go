package venom_test

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/shakefu/venom"
)

// exitError demonstrates implementing venom.ExitCoder for custom exit codes.
type exitError struct {
	msg  string
	code int
}

func (e *exitError) Error() string  { return e.msg }
func (e *exitError) ErrorCode() int { return e.code }

func ExampleNew() {
	app := venom.New(
		venom.WithName("myapp"),
		venom.WithVersion("1.0.0"),
		venom.WithEnvPrefix("MYAPP"),
		venom.WithConfigName(".myapp"),
		venom.WithConfigPaths(".", "$HOME"),
	)
	fmt.Println(app != nil)
	// Output:
	// true
}

func ExampleRegister() {
	venom.Register(&venom.FuncMeta{
		FullName:    "example.serve",
		CommandPath: []string{"serve"},
		Description: "Start the HTTP server",
		Params: []venom.ParamMeta{
			{Name: "port", Type: "int", FlagName: "port", Short: "p", Default: "8080", Desc: "port to listen on"},
			{Name: "host", Type: "string", FlagName: "host", Default: "localhost", Desc: "host to bind"},
		},
	})
	fmt.Println("registered")
	// Output:
	// registered
}

func ExampleRegister_withPositionalArgs() {
	venom.Register(&venom.FuncMeta{
		FullName:    "example.copyFiles",
		CommandPath: []string{"copy-files"},
		Description: "Copy files to destination",
		Params: []venom.ParamMeta{
			{Name: "verbose", Type: "bool", FlagName: "verbose", Short: "v", Desc: "enable verbose output"},
		},
		PositionalArgs: []venom.PositionalArgMeta{
			{Name: "src", Type: "string", Position: 0, Cardinality: venom.ArgRequired, Desc: "source path"},
			{Name: "dst", Type: "string", Position: 1, Cardinality: venom.ArgOptional, Desc: "destination path"},
			{Name: "extra", Type: "[]string", Position: 2, Cardinality: venom.ArgVariadic, Desc: "additional files"},
		},
	})
	fmt.Println("registered")
	// Output:
	// registered
}

func ExampleExitCoder() {
	var err error = &exitError{msg: "validation failed", code: 2}

	if ec, ok := err.(venom.ExitCoder); ok {
		fmt.Println(ec.ErrorCode())
	}
	// Output:
	// 2
}

// mapSource is a minimal in-memory venom.Source for the examples.
type mapSource struct {
	mu   sync.Mutex
	vals map[string]any
	subs map[int]func([]string)
	next int
}

func (m *mapSource) Lookup(key string) (any, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.vals[key]
	return v, ok
}

func (m *mapSource) OnChange(fn func([]string)) func() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.subs == nil {
		m.subs = map[int]func([]string){}
	}
	id := m.next
	m.next++
	m.subs[id] = fn
	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		delete(m.subs, id)
	}
}

// set changes the cached value (deleting it when v is nil) and notifies
// subscribers, as a real store's watcher would.
func (m *mapSource) set(key string, v any) {
	m.mu.Lock()
	if v == nil {
		delete(m.vals, key)
	} else {
		m.vals[key] = v
	}
	subs := make([]func([]string), 0, len(m.subs))
	for _, fn := range m.subs {
		subs = append(subs, fn)
	}
	m.mu.Unlock()
	for _, fn := range subs {
		fn([]string{key})
	}
}

// yass: settings@Setting.Get::RETURN[1]#58fca463	MUST	return the setting's current resolved value
// yass: settings@Setting.OnChange::SIDE-EFFECT[1]#1b4777e9	MUST	call every registered callback with the previous and new values after the new value is visible to Get
// yass: settings@SourceUpdate::RETURN[1]#dff08167	MUST	re-resolve every setting whose source key is in the list by SettingPrecedence
// yass: settings@SourceUpdate::SIDE-EFFECT[1]#57034144	MUST	fall back to the next layer, which is the default unless an environment or config-file value pins the setting
func ExampleSetting_withSource() {
	reg := venom.NewSettings()
	workers := venom.DefineSetting(reg, "workers", venom.SettingSpec[int]{Default: 2})

	// Source keys are "<app>.<key>": setting "workers" in app "myapp" reads
	// "myapp.workers".
	src := &mapSource{vals: map[string]any{"myapp.workers": 4}}
	if err := reg.Load(venom.WithName("myapp"), venom.WithSource(src)); err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(workers.Get(), workers.Info().Layer)

	cancel := workers.OnChange(func(old, new int) {
		fmt.Printf("OnChange: %d -> %d (Get=%d)\n", old, new, workers.Get())
	})
	defer cancel()

	src.set("myapp.workers", "8") // text converts like an environment value
	fmt.Println(workers.Get(), workers.Info().Layer)

	src.set("myapp.workers", nil) // the source drops the key
	fmt.Println(workers.Get(), workers.Info().Layer)
	// Output:
	// 4 source
	// OnChange: 4 -> 8 (Get=8)
	// 8 source
	// OnChange: 8 -> 2 (Get=2)
	// 2 default
}

// exampleDeploy has a plain parameter, region, read once when the command
// starts, and a live parameter, batch, that follows the source while the
// command runs. The source changes both mid-run.
func exampleDeploy(ctx context.Context, region string, batch *venom.Setting[int]) error {
	cancel := batch.OnChange(func(old, new int) { fmt.Printf("  OnChange: batch %d -> %d\n", old, new) })
	defer cancel()
	fmt.Printf("region=%s batch=%d (%s)\n", region, batch.Get(), batch.Info().Layer)
	exampleSrc.set("myapp.region", "us")
	exampleSrc.set("myapp.batch", batch.Get()+10)
	fmt.Printf("region=%s batch=%d (%s)\n", region, batch.Get(), batch.Info().Layer)
	return nil
}

// exampleSrc is the source ExampleSetting_liveParameter attaches.
var exampleSrc *mapSource

func init() {
	// What venom generate writes for exampleDeploy:
	//
	//	region string,              // @default local
	//	batch *venom.Setting[int],  // @default 1 @desc "items per batch"
	venom.Register(&venom.FuncMeta{
		FullName:    "github.com/shakefu/venom_test.exampleDeploy",
		CommandPath: []string{"deploy"},
		Params: []venom.ParamMeta{
			{Name: "region", Type: "string", FlagName: "region", Default: "local"},
			{Name: "batch", Type: "int", FlagName: "batch", Default: "1", Desc: "items per batch", Live: true},
		},
	})
}

// yass: parameters@ParameterSource::RETURN[1]#a2cb30ca	MUST	resolve that command's flag parameters by ParameterSourceResolution, once per dispatch, before the command function is invoked
// yass: parameters@ParameterSource::RETURN[2]#485c1887	MUST	hand the command function the converted value as a plain value that later source changes do not alter
// yass: parameters@ParameterSource::RETURN[5]#fca48660	MUST-NOT	hand the command function a Source value kept by an earlier dispatch
// yass: parameters@LiveParameter::RETURN[3]#28bde6a4	MUST	pass the command function the *Setting[T] handle of the setting the parameter declares, where T is the Go type Type names
// yass: parameters@LiveParameter::RETURN[5]#5c93559a	MUST	resolve the handle's value by SettingPrecedence with the flag layer LiveFlagPin defines ranked above every other layer
// yass: parameters@LiveParameter::SIDE-EFFECT[1]#7cb64bc6	MUST	pin the setting to the flag's value by LiveFlagPin
// yass: parameters@LiveParameter::SIDE-EFFECT[2]#f892b000	MUST-NOT	change its value or fire OnChange on a source notification, a later load or Detach
// yass: parameters@LiveParameter::SIDE-EFFECT[3]#1e25ce66	MUST	make the new value visible to Get and fire OnChange
// yass: parameters@LiveParameter::INVARIANT[1]#9b8c836a	MUST	use the flag name unchanged as the setting key, so the setting's environment name, config-file key and source key are the flag's
func ExampleSetting_liveParameter() {
	exampleSrc = &mapSource{vals: map[string]any{"myapp.region": "eu", "myapp.batch": 10}}
	root, _, err := venom.New(
		venom.WithName("myapp"),
		venom.WithConfigName(".venom-example-none"), // no config file
		venom.WithSettings(venom.NewSettings()),
		venom.WithSource(exampleSrc),
	).Build(exampleDeploy)
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, args := range [][]string{{"deploy"}, {"deploy", "--batch", "5"}} {
		fmt.Println("$ myapp", strings.Join(args, " "))
		root.SetArgs(args)
		if err := root.Execute(); err != nil {
			fmt.Println(err)
		}
	}
	// Output:
	// $ myapp deploy
	// region=eu batch=10 (source)
	//   OnChange: batch 10 -> 20
	// region=eu batch=20 (source)
	// $ myapp deploy --batch 5
	// region=us batch=5 (flag)
	// region=us batch=5 (flag)
}
