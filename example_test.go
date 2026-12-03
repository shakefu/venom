package venom_test

import (
	"fmt"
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
