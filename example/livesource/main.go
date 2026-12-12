// Livesource example: settings and parameters that change while the
// program runs.
//
// The dynamic source here is a small in-memory map, so the example needs no
// external service. A goroutine changes the source between ticks while a
// command prints what it sees:
//
//   - watch prints the workers setting (declared with venom.NewSetting): the
//     new value is seen without a restart, a value that fails validation is
//     rejected (one warning, last good value kept), and removing the key falls
//     back to the default.
//   - serve has a plain parameter, region, read from the source once when the
//     command starts, and a live parameter, batch (*venom.Setting[int]), that
//     follows the source while the command runs. Given on the command line,
//     --batch pins the value: the source cannot change it.
//
// WithConfigCommand adds venom's built-in config command, which lists every
// setting, live parameters included, and every plain flag parameter with its
// value and the layer it came from. Plain parameters such as region also show
// their declaring command in the COMMAND column.
//
//	go run . watch
//	go run . serve
//	go run . serve --batch 5              # the flag pins batch against the source
//	go run . config
//	go run . config get region            # the plain parameter and its command
//	go run . config get batch             # every name batch has in each layer
//	LIVESOURCE_WORKERS=3 go run . watch   # the environment pins workers: the source cannot change it
//	LIVESOURCE_MODE=normal go run . config # mode now comes from env, not the source
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"sync"
	"time"

	"github.com/shakefu/venom"
)

//go:generate venom generate

var (
	workers = venom.NewSetting("workers", venom.SettingSpec[int]{
		Default:  2,
		Desc:     "number of workers",
		Validate: positive,
	})
	mode = venom.NewSetting("mode", venom.SettingSpec[string]{
		Default:  "normal",
		Desc:     "service mode",
		Validate: venom.OneOf("normal", "drain"),
	})
)

// src is the dynamic layer. Source keys are "<app>.<key>" by default, so
// setting "workers" in app "livesource" reads "livesource.workers", and flag
// --region reads "livesource.region".
var src = newMemSource(map[string]any{
	"livesource.mode":   "drain",
	"livesource.region": "eu",
})

// tick is the pause between iterations of the watch loop.
const tick = 50 * time.Millisecond

// @cmd print the workers setting while the source changes underneath it
func watch(ctx context.Context) error {
	cancel := workers.OnChange(func(old, new int) {
		fmt.Printf("  OnChange: workers %d -> %d\n", old, new)
	})
	defer cancel()
	show := func() { fmt.Printf("workers=%d (%s)\n", workers.Get(), workers.Info().Layer) }
	return ticks(show, []change{
		{"source sets livesource.workers=4", func() { src.Set("livesource.workers", 4) }},
		{"source sets livesource.workers=0 (fails Validate)", func() { src.Set("livesource.workers", 0) }},
		{"source sets livesource.workers=8", func() { src.Set("livesource.workers", 8) }},
		{"source removes livesource.workers", func() { src.Delete("livesource.workers") }},
	})
}

// @cmd serve with a region read once and a batch size that follows the source
func serve(
	ctx context.Context,
	region string, // @default local @desc "region to serve, read once at start"
	batch *venom.Setting[int], // @default 10 @desc "items per batch, live"
) error {
	cancel := batch.OnChange(func(old, new int) {
		fmt.Printf("  OnChange: batch %d -> %d\n", old, new)
	})
	defer cancel()
	show := func() { fmt.Printf("region=%s batch=%d (%s)\n", region, batch.Get(), batch.Info().Layer) }
	return ticks(show, []change{
		{"source sets livesource.region=us, livesource.batch=20", func() {
			src.Set("livesource.region", "us")
			src.Set("livesource.batch", 20)
		}},
		{"source removes livesource.batch", func() { src.Delete("livesource.batch") }},
	})
}

// change is one step a real store would take on its own: another process
// writes the key, the store's watcher updates its cache and notifies venom.
type change struct {
	say string
	do  func()
}

// ticks calls show once per tick, applying one change from another
// goroutine between ticks.
func ticks(show func(), changes []change) error {
	apply := make(chan func())
	applied := make(chan struct{})
	go func() {
		for f := range apply {
			f()
			applied <- struct{}{}
		}
	}()
	defer close(apply)

	for i := 0; ; i++ {
		fmt.Printf("tick %d: ", i+1)
		show()
		if i == len(changes) {
			return nil
		}
		time.Sleep(tick)
		fmt.Printf("  %s\n", changes[i].say)
		apply <- changes[i].do
		<-applied
	}
}

func main() {
	// The rejected-value warning goes to this logger; drop the timestamp so
	// the output reads the same on every run.
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
			if a.Key == slog.TimeKey && len(groups) == 0 {
				return slog.Attr{}
			}
			return a
		},
	}))
	app := venom.New(
		venom.WithName("livesource"),
		venom.WithSource(src),
		venom.WithLogger(logger),
		venom.WithConfigCommand(""), // the built-in config command
	)
	app.Execute(watch, serve)
}

func positive(n int) error {
	if n < 1 {
		return errors.New("must be at least 1")
	}
	return nil
}

// memSource is a minimal venom.Source: Lookup reads a map under a lock and
// never blocks for long, and Set and Delete notify subscribers with the keys
// that changed, outside the lock.
type memSource struct {
	mu   sync.Mutex
	vals map[string]any
	subs map[int]func([]string)
	next int
}

// newMemSource copies initial, so later changes to the caller's map do not
// reach the source behind its lock; a nil map starts empty.
func newMemSource(initial map[string]any) *memSource {
	vals := make(map[string]any, len(initial))
	maps.Copy(vals, initial)
	return &memSource{vals: vals, subs: map[int]func([]string){}}
}

func (m *memSource) Lookup(key string) (any, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.vals[key]
	return v, ok
}

func (m *memSource) OnChange(fn func(keys []string)) (cancel func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := m.next
	m.next++
	m.subs[id] = fn
	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		delete(m.subs, id)
	}
}

func (m *memSource) Set(key string, v any) {
	m.mu.Lock()
	m.vals[key] = v
	m.mu.Unlock()
	m.notify(key)
}

func (m *memSource) Delete(key string) {
	m.mu.Lock()
	delete(m.vals, key)
	m.mu.Unlock()
	m.notify(key)
}

func (m *memSource) notify(key string) {
	m.mu.Lock()
	subs := make([]func([]string), 0, len(m.subs))
	for _, fn := range m.subs {
		subs = append(subs, fn)
	}
	m.mu.Unlock()
	for _, fn := range subs {
		fn([]string{key})
	}
}
