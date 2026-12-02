// Settings example: configuration that is not a flag.
//
// Settings are typed, dotted keys declared with venom.NewSetting. They
// resolve from the environment (SETTINGS_EXAMPLE_WORKER_MEMORY), the config
// file (worker.memory in .settings-example.yaml), an optional dynamic
// Source, and finally the declared default. Execute loads them before any
// command runs; Get is lock-free and always returns the current value.
//
// WithConfigCommand adds venom's built-in, read-only config command, which
// shows every setting, its value and the layer it came from:
//
//	go run . config                    # poll.interval comes from the source
//	go run . config list --json
//	go run . config get worker.memory  # every name the setting has
//	go run . config check role bogus   # fails: not one of [host worker]
//	go run . config check role worker
//	SETTINGS_EXAMPLE_WORKER_MEMORY=2GiB go run . config
//	SETTINGS_EXAMPLE_API_TOKEN=hunter2 go run . config   # shown as ****
//	SETTINGS_EXAMPLE_ROLE=nope go run . run      # error when the command runs
//	SETTINGS_EXAMPLE_ROLE=nope go run . config   # still works, shows the error
package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/shakefu/venom"
)

//go:generate venom generate

// A library would declare these as package variables too; they need no
// command and no codegen.
var (
	workerMemory = venom.NewSetting("worker.memory", venom.SettingSpec[int64]{
		Default: 512 << 20,
		Desc:    "memory limit per worker, e.g. 512MiB",
		Parse:   parseBytes,
	})
	role = venom.NewSetting("role", venom.SettingSpec[string]{
		Default:  "host",
		Desc:     "process role",
		Validate: venom.OneOf("host", "worker"),
	})
	pollInterval = venom.NewSetting("poll.interval", venom.SettingSpec[time.Duration]{
		Default: 10 * time.Second,
		Desc:    "how often to poll",
	})
	// Secret values are redacted in List (and so in the config command),
	// in warnings and in load errors; Get returns the real value.
	apiToken = venom.NewSetting("api.token", venom.SettingSpec[string]{
		Desc:   "token for the upstream API",
		Secret: true,
	})
)

// @cmd run with the current settings, following live changes
func run(ctx context.Context) error {
	cancel := role.OnChange(func(old, new string) {
		fmt.Printf("role changed: %s -> %s\n", old, new)
	})
	defer cancel()

	// A real source (an etcd-backed cache, say) would change on its own;
	// this one is driven by hand to show a live update and a rejected value.
	demo.set("settings-example.role", "worker")
	demo.set("settings-example.role", "bogus") // logged once, ignored
	fmt.Printf("role=%s memory=%d poll=%s token set=%t\n", role.Get(), workerMemory.Get(), pollInterval.Get(), apiToken.Get() != "")
	return nil
}

// demo is an in-memory Source, seeded with one value so config shows a
// setting that comes from the source.
var demo = &mapSource{vals: map[string]any{"settings-example.poll.interval": "30s"}}

func main() {
	app := venom.New(
		venom.WithName("settings-example"),
		venom.WithSource(demo),
		venom.WithConfigCommand(""), // the built-in config command
	)
	app.Execute(run)
}

// parseBytes accepts a byte count with an optional KiB, MiB or GiB suffix.
func parseBytes(raw any) (int64, error) {
	s := strings.TrimSpace(fmt.Sprint(raw))
	mult := int64(1)
	for suffix, m := range map[string]int64{"KiB": 1 << 10, "MiB": 1 << 20, "GiB": 1 << 30} {
		if strings.HasSuffix(s, suffix) {
			s, mult = strings.TrimSuffix(s, suffix), m
			break
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("invalid byte size %q", raw)
	}
	return n * mult, nil
}

// mapSource is a minimal venom.Source backed by a map.
type mapSource struct {
	mu   sync.Mutex
	vals map[string]any
	subs []func([]string)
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
	m.subs = append(m.subs, fn)
	i := len(m.subs) - 1
	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.subs[i] = nil
	}
}

func (m *mapSource) set(key string, v any) {
	m.mu.Lock()
	m.vals[key] = v
	subs := append([]func([]string){}, m.subs...)
	m.mu.Unlock()
	for _, fn := range subs {
		if fn != nil {
			fn([]string{key})
		}
	}
}
