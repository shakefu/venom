package venom

import (
	"fmt"
	"log/slog"
	"strconv"
	"sync"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// paramSource resolves the executing command's flag parameters from the
// App's Source, implementing parameters@ParameterSource. One value lives for
// one prepared App, so a rejected value warns once across dispatches.
//
// resolve runs in the root PersistentPreRunE and keeps the converted values
// for that one dispatch, outside viper; the command's RunE takes them with
// take and uses each only while viper reports its key unset. Nothing is
// written to viper, so its defaults stay what the App, its extensions and
// the embedder wrote.
type paramSource struct {
	cfg    *appConfig
	v      *viper.Viper
	metas  []*FuncMeta
	mu     sync.Mutex
	cmd    *cobra.Command  // command the kept values belong to
	kept   map[string]any  // config key -> converted Source value
	warned map[string]bool // source key and value already rejected
}

func newParamSource(cfg *appConfig, v *viper.Viper, metas []*FuncMeta) *paramSource {
	return &paramSource{cfg: cfg, v: v, metas: metas, warned: map[string]bool{}}
}

// take returns the Source values resolve kept for cmd's current dispatch and
// forgets them, so no later dispatch sees them. It returns nil when nothing
// was kept for cmd.
func (ps *paramSource) take(cmd *cobra.Command) map[string]any {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if ps.cmd != cmd {
		return nil
	}
	kept := ps.kept
	ps.cmd, ps.kept = nil, nil
	return kept
}

// resolve implements parameters@ParameterSourceResolution for cmd. It runs
// in the root PersistentPreRunE after bindCommandFlags.
func (ps *paramSource) resolve(cmd *cobra.Command) {
	ps.mu.Lock()
	ps.cmd, ps.kept = nil, nil // every dispatch reads the source afresh
	ps.mu.Unlock()
	src := ps.cfg.settings.source
	if src == nil {
		return
	}
	meta := metaForCommand(cmd, ps.metas)
	if meta == nil {
		return
	}
	kept := map[string]any{}
	for _, p := range meta.Params {
		conv := paramConverter(p.Type)
		if conv == nil || p.Live {
			continue // a live parameter resolves as a setting
		}
		key := flagToConfigKey(p.FlagName)
		if ps.v.IsSet(key) {
			continue // flag, env, config file, or Set/SetDefault by an extension or embedder
		}
		srcKey := paramSourceKey(ps.cfg, p.FlagName)
		raw, ok := src.Lookup(srcKey)
		if !ok {
			continue
		}
		val, err := conv(raw)
		if err != nil {
			ps.warn(p, srcKey, raw, err)
			continue
		}
		kept[key] = val
	}
	ps.mu.Lock()
	ps.cmd, ps.kept = cmd, kept
	ps.mu.Unlock()
}

// warn logs a rejected source value once per source key and value.
func (ps *paramSource) warn(p ParamMeta, srcKey string, raw any, err error) {
	id := fmt.Sprintf("%s\x00%T:%#v", srcKey, raw, raw)
	if ps.warned[id] {
		return
	}
	ps.warned[id] = true
	logger := ps.cfg.settings.logger
	if logger == nil {
		logger = slog.Default()
	}
	b := settingBase{secret: p.Secret, typeName: p.Type} // redacts a @secret parameter's value and error
	logger.Warn("venom: rejected source value; using the default",
		"flag", p.FlagName, "source_key", srcKey, "value", b.redact(raw), "error", b.redactErr(err))
}

// paramSourceKey implements parameters@ParameterSourceKey: the derivation
// of an app-relative setting's source key, applied to the flag name.
func paramSourceKey(cfg *appConfig, flag string) string {
	b := settingBase{key: flag}
	return b.sourceKeyFor(cfg.appName, cfg.settings.sourcePrefix)
}

// paramConverter returns the settings@BuiltinConversions converter for a
// parameters@ParameterTypes type, or nil for any other type.
func paramConverter(typ string) func(any) (any, error) {
	switch typ {
	case "string":
		return convString
	case "bool":
		return convBool
	case "int":
		return func(raw any) (any, error) {
			n, err := convInt(raw, strconv.IntSize)
			return int(n), err
		}
	case "int64":
		return func(raw any) (any, error) { return convInt(raw, 64) }
	case "float64":
		return convFloat
	case "time.Duration":
		return convDuration
	case "[]string":
		return convStrings
	}
	return nil
}
