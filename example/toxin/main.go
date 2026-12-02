// Toxin example: a toxin Config as venom's dynamic source.
//
// toxin (github.com/shakefu/toxin) is a configuration store with optional
// etcd3 storage. Its *toxin.Config has Lookup, a read of its local cache that
// never blocks on etcd, and OnChange, which reports the keys whose cached
// values changed, so it satisfies venom.Source as it is. venom imports no
// store; toxin imports venom. This directory is its own Go module so that
// venom's go.mod never requires toxin; build and run it from here.
//
// With no etcd members toxin dials nothing and serves in-process values and
// JSON config files, so the example runs with no external service:
//
//	go run . show                          # every setting at its default
//	TOXIN_CONFIG=toxin.json go run . show  # workers and mode from toxin's config file
//	go run . watch                         # values change in toxin's cache; venom follows
//	TOXIN_EXAMPLE_WORKERS=3 go run . watch # the environment pins workers against the source
//
// To read from etcd instead, name the members in TOXIN_ETCD, the namespace
// in TOXIN_PREFIX (default "config/"), and set TOXIN_WATCH so toxin follows
// changes. Setting key "workers" in app "toxin-example" reads source key
// "toxin-example.workers", etcd key /config/toxin-example.workers:
//
//	TOXIN_ETCD=127.0.0.1:2379 TOXIN_WATCH=1 go run . show
//	toxin set config/ toxin-example.workers 6
//
// watch writes only toxin's in-process cache (toxin.CacheOnly), never etcd.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/shakefu/toxin"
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

// store is the toxin Config venom reads; main constructs it.
var store *toxin.Config

// @cmd list every setting, its value and the layer it came from
func show(ctx context.Context) error {
	fmt.Printf("%-8s %-7s %-8s %-23s %s\n", "KEY", "VALUE", "LAYER", "ENV", "SOURCE KEY")
	for _, s := range venom.DefaultSettings().List() {
		fmt.Printf("%-8s %-7v %-8s %-23s %s\n", s.Key, s.Value, s.Layer, s.Env, s.SourceKey)
	}
	return nil
}

// @cmd change workers in toxin's cache and print what venom sees
func watch(ctx context.Context) error {
	cancel := workers.OnChange(func(old, new int) {
		fmt.Printf("  OnChange: workers %d -> %d\n", old, new)
	})
	defer cancel()

	// toxin runs OnChange callbacks on its own goroutine, one at a time, in
	// registration order. venom subscribed when Execute loaded the settings,
	// so a callback registered now runs after venom has seen the change.
	synced := make(chan struct{}, 1)
	stop := store.OnChange(func([]string) { synced <- struct{}{} })
	defer stop()

	fmt.Printf("workers=%d (%s)\n", workers.Get(), workers.Info().Layer)
	for _, v := range []any{4, "lots", 8} {
		fmt.Printf("toxin sets toxin-example.workers=%v\n", v)
		if err := store.Set("toxin-example.workers", v, toxin.CacheOnly(true)); err != nil {
			return err
		}
		select {
		case <-synced:
		case <-time.After(5 * time.Second):
			return errors.New("toxin did not report the change")
		}
		fmt.Printf("workers=%d (%s)\n", workers.Get(), workers.Info().Layer)
	}
	return nil
}

func main() {
	var err error
	// No options: TOXIN_ETCD, TOXIN_PREFIX, TOXIN_CONFIG and TOXIN_WATCH
	// come from the environment. toxin.WithHosts, WithPrefix, WithConfigFile
	// and WithWatch set the same things in code.
	store, err = toxin.New()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer store.Close()

	// Warm the cache before venom loads, so the first Get already sees the
	// stored values. Without etcd this reads the config files again. If etcd
	// is unreachable, Load fails once its dial times out; toxin keeps
	// retrying in the background and the values arrive later through
	// OnChange. Until then settings use their defaults.
	if _, err := store.Load(); err != nil {
		fmt.Fprintln(os.Stderr, "toxin load:", err)
	}

	app := venom.New(
		venom.WithName("toxin-example"),
		venom.WithSource(store),
		venom.WithLogger(logger()),
	)
	app.Execute(show, watch)
}

func positive(n int) error {
	if n < 1 {
		return errors.New("must be at least 1")
	}
	return nil
}

// logger writes venom's rejected-value warning to stdout without a
// timestamp, so the output reads the same on every run.
func logger() *slog.Logger {
	return slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
			if a.Key == slog.TimeKey && len(groups) == 0 {
				return slog.Attr{}
			}
			return a
		},
	}))
}
