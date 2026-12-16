package venom

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

var resolution46Got []any

func resolution46Serve(_ context.Context, text string, count int, wide int64, ratio float64, enabled bool, tags []string, delay time.Duration) error {
	resolution46Got = []any{text, count, wide, ratio, enabled, tags, delay}
	return nil
}

var resolution46Keys = []string{"text", "count", "wide", "ratio", "enabled", "tags", "delay"}
var resolution46Types = []string{"string", "int", "int64", "float64", "bool", "[]string", "time.Duration"}

func resolution46Build(t *testing.T, defaults []string, extra ...Option) (*cobra.Command, *viper.Viper) {
	t.Helper()
	if defaults == nil {
		defaults = []string{"annotation", "7", "8", "1.25", "true", "ignored,annotation", "2s"}
	}
	params := make([]ParamMeta, len(resolution46Keys))
	for i, key := range resolution46Keys {
		params[i] = ParamMeta{Name: key, FlagName: key, Type: resolution46Types[i], Default: defaults[i]}
		t.Setenv("RESOLUTION46_"+strings.ToUpper(key), "")
	}
	Register(&FuncMeta{FullName: funcName(resolution46Serve), CommandPath: []string{"resolution46-serve"}, Params: params})
	opts := []Option{WithName("resolution46"), WithConfigPaths(t.TempDir()), WithConfigName("cfg"), WithSettings(NewSettings()), WithConfigCommand("")}
	root, v, err := New(append(opts, extra...)...).Build(resolution46Serve)
	if err != nil {
		t.Fatal(err)
	}
	return root, v
}

type resolution46Row struct {
	Key     string
	Default any
	Value   any
	Layer   string
}

func resolution46Report(t *testing.T, root *cobra.Command, args ...string) []resolution46Row {
	t.Helper()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(io.Discard)
	root.SetArgs(append(args, "--json"))
	if err := root.Execute(); err != nil {
		t.Errorf("%v: unexpected report error: %v", args, err)
		return nil
	}
	var report struct{ Parameters []resolution46Row }
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Errorf("decode %v: %v; output %s", args, err, out.String())
	}
	return report.Parameters
}

func resolution46Check(t *testing.T, rows []resolution46Row, key string, value any, layer string) {
	t.Helper()
	for _, row := range rows {
		if row.Key == key {
			if !reflect.DeepEqual(row.Value, value) || row.Layer != layer {
				t.Errorf("%s: value/layer = %#v/%s, want %#v/%s", key, row.Value, row.Layer, value, layer)
			}
			return
		}
	}
	t.Errorf("missing parameter %q in %#v", key, rows)
}

func resolution46Set(values map[string]any, defaults bool) Option {
	return WithViper(func(v *viper.Viper) error {
		for key, value := range values {
			if defaults {
				v.SetDefault(key, value)
			} else {
				v.Set(key, value)
			}
		}
		return nil
	})
}

// yass: settings@ConfigCommand::RETURN[15]#b21c48b4
// yass: settings@ConfigCommand::RETURN[24]#0e968305
// yass: settings@ConfigCommand::RETURN[3]#2b2f92e9
func TestConfigParameterResolution46Defaults(t *testing.T) {
	for _, tc := range []struct {
		name     string
		defaults []string
		want     []any
	}{
		{"annotations", nil, []any{"annotation", float64(7), float64(8), 1.25, true, []any{}, "2s"}},
		{"empty", []string{"", "", "", "", "", "", ""}, []any{"", float64(0), float64(0), float64(0), false, []any{}, "0s"}},
		{"invalid", []string{" literal ", "bad", "bad", "bad", "TRUE", "a,b", "bad"}, []any{" literal ", float64(0), float64(0), float64(0), false, []any{}, "0s"}},
		{"overflow", []string{"x", "999999999999999999999999", "-999999999999999999999999", "1e999", "1", "ignored", "999999999999999999999h"}, []any{"x", float64(int(^uint(0) >> 1)), float64(math.MinInt64), "+Inf", false, []any{}, "0s"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, _ := resolution46Build(t, tc.defaults)
			rows := resolution46Report(t, root, "config", "list")
			for i, key := range resolution46Keys {
				resolution46Check(t, rows, key, tc.want[i], "default")
				for _, row := range rows {
					if row.Key == key && !reflect.DeepEqual(row.Default, tc.want[i]) {
						t.Errorf("%s default = %#v, want %#v", key, row.Default, tc.want[i])
					}
				}
			}
		})
	}
}

// yass: settings@ConfigCommand::RETURN[15]#b21c48b4
func TestConfigParameterResolution46AllTypes(t *testing.T) {
	for _, layer := range []string{"env", "config", "viper", "source"} {
		t.Run(layer, func(t *testing.T) {
			raw := map[string]any{"text": "current", "count": "12", "wide": "13", "ratio": "2.5", "enabled": "false", "tags": " a, b ,, c ", "delay": "1500ms"}
			want := []any{"current", float64(12), float64(13), 2.5, false, []any{"a,", "b", ",,", "c"}, "1.5s"}
			var opts []Option
			if layer == "source" {
				values := map[string]any{}
				for k, v := range raw {
					values["resolution46."+k] = v
				}
				opts = append(opts, WithSource(newRecSource(values)))
				want[5] = []any{"a", "b", "c"}
			}
			if layer == "viper" {
				opts = append(opts, resolution46Set(raw, false))
			}
			if layer == "config" {
				opts = append(opts, writeConfig(t, "text: current\ncount: '12'\nwide: '13'\nratio: '2.5'\nenabled: 'false'\ntags: ' a, b ,, c '\ndelay: 1500ms\n")...)
			}
			root, _ := resolution46Build(t, nil, opts...)
			if layer == "env" {
				for k, v := range raw {
					t.Setenv("RESOLUTION46_"+strings.ToUpper(k), v.(string))
				}
			}
			rows := resolution46Report(t, root, "config")
			for i, key := range resolution46Keys {
				resolution46Check(t, rows, key, want[i], layer)
			}
		})
	}
}

// yass: settings@ConfigCommand::RETURN[15]#b21c48b4
// yass: settings@ConfigCommand::SIDE-EFFECT[7]#b47c3210
func TestConfigParameterResolution46Precedence(t *testing.T) {
	for _, tc := range []struct {
		name                                 string
		source, config, env, set, setDefault bool
		want                                 float64
		layer                                string
	}{
		{"default", false, false, false, false, false, 7, "default"},
		{"source over default", true, false, false, false, false, 20, "source"},
		{"config over source", true, true, false, false, false, 30, "config"},
		{"env over config", true, true, true, false, false, 40, "env"},
		{"Set over env", true, false, true, true, false, 50, "viper"},
		// Only a Set outranks the environment, so with the variable set the
		// label is viper even when the config file holds the key too.
		{"Set over env and config", true, true, true, true, false, 50, "viper"},
		// With no variable set viper cannot tell a Set from the config file.
		{"Set over config labelled config", true, true, false, true, false, 50, "config"},
		{"SetDefault over source", true, false, false, false, true, 60, "viper"},
		{"env over SetDefault", true, false, true, false, true, 40, "env"},
		{"config over SetDefault", true, true, false, false, true, 30, "config"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var opts []Option
			src := newRecSource(map[string]any{"resolution46.count": 20})
			if tc.source {
				opts = append(opts, WithSource(src))
			}
			if tc.config {
				opts = append(opts, writeConfig(t, "count: 30\n")...)
			}
			if tc.set {
				opts = append(opts, resolution46Set(map[string]any{"count": 50}, false))
			}
			if tc.setDefault {
				opts = append(opts, resolution46Set(map[string]any{"count": 60}, true))
			}
			root, _ := resolution46Build(t, nil, opts...)
			if tc.env {
				t.Setenv("RESOLUTION46_COUNT", "40")
			}
			resolution46Check(t, resolution46Report(t, root, "config", "get", "count"), "count", tc.want, tc.layer)
			if tc.layer != "source" && src.lookedUp("resolution46.count") {
				t.Error("Source consulted despite a higher layer or absent Source option")
			}
		})
	}
}

// yass: settings@ConfigCommand::RETURN[15]#b21c48b4
func TestConfigParameterResolution46EnvironmentNames(t *testing.T) {
	for _, tc := range []struct {
		name, automatic, bound string
		allow                  bool
		want                   float64
		layer                  string
	}{
		{"automatic first", "41", "42", false, 41, "env"},
		{"bound fallback", "", "42", false, 42, "env"},
		{"empty ignored", "", "", false, 20, "source"},
		{"empty automatic accepted", "", "42", true, 0, "env"},
		{"empty bound accepted", "", "", true, 0, "env"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, _ := resolution46Build(t, nil, WithEnvPrefix("resolution-low46"), WithAllowEmptyEnv(tc.allow),
				WithSource(newRecSource(map[string]any{"resolution46.count": 20})))
			t.Setenv("RESOLUTION_LOW46_COUNT", tc.automatic)
			t.Setenv("resolution_low46_COUNT", tc.bound)
			if tc.name == "empty bound accepted" {
				if err := os.Unsetenv("RESOLUTION_LOW46_COUNT"); err != nil {
					t.Fatal(err)
				}
			}
			resolution46Check(t, resolution46Report(t, root, "config", "get", "count"), "count", tc.want, tc.layer)
		})
	}
	// Viper Set matching the environment text uses the env label by contract.
	t.Run("equal raw override", func(t *testing.T) {
		root, _ := resolution46Build(t, nil, resolution46Set(map[string]any{"count": "42"}, false))
		t.Setenv("RESOLUTION46_COUNT", "42")
		resolution46Check(t, resolution46Report(t, root, "config"), "count", float64(42), "env")
	})
}

// yass: settings@ConfigCommand::ERROR[11]#cce2126a
// yass: settings@ConfigCommand::RETURN[15]#b21c48b4
func TestConfigParameterResolution46InvalidViper(t *testing.T) {
	for _, tc := range []struct {
		key string
		raw any
	}{
		{"count", "many"}, {"count", 1.5}, {"count", "9999999999999999999999999"},
		{"wide", "many"}, {"wide", "9999999999999999999999999"},
		{"ratio", "many"}, {"enabled", "maybe"}, {"delay", "30"}, {"delay", float64(30)},
	} {
		for _, mode := range []string{"bare", "list", "get"} {
			for _, layer := range []string{"env", "config", "viper"} {
				t.Run(tc.key+"/"+strconv.FormatBool(reflect.TypeOf(tc.raw).Kind() == reflect.String)+"/"+mode+"/"+layer+"/"+resolution46String(tc.raw), func(t *testing.T) {
					var opts []Option
					if layer == "env" {
						if _, ok := tc.raw.(string); !ok {
							t.Skip("environment carries text only")
						}
					}
					if layer == "viper" {
						opts = append(opts, resolution46Set(map[string]any{tc.key: tc.raw}, false))
					}
					if layer == "config" {
						b, err := json.Marshal(map[string]any{tc.key: tc.raw})
						if err != nil {
							t.Fatal(err)
						}
						opts = append(opts, writeConfig(t, string(b))...)
					}
					root, _ := resolution46Build(t, nil, opts...)
					if layer == "env" {
						t.Setenv("RESOLUTION46_"+strings.ToUpper(tc.key), tc.raw.(string))
					}
					args := []string{"config"}
					if mode == "list" {
						args = append(args, "list")
					}
					if mode == "get" {
						args = append(args, "get", tc.key)
					}
					resolution46Check(t, resolution46Report(t, root, args...), tc.key, tc.raw, layer)
				})
			}
		}
	}
}

// yass: settings@ConfigCommand::ERROR[11]#cce2126a
// yass: settings@ConfigCommand::RETURN[15]#b21c48b4
func TestConfigParameterResolution46InvalidViperText(t *testing.T) {
	const raw = "invalid-count46"
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"bare", []string{"config"}},
		{"list", []string{"config", "list"}},
		{"get", []string{"config", "get", "count"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, _ := resolution46Build(t, nil, resolution46Set(map[string]any{"count": raw}, false))
			var out bytes.Buffer
			root.SetOut(&out)
			root.SetErr(io.Discard)
			root.SetArgs(tc.args)
			if err := root.Execute(); err != nil {
				t.Errorf("text report returned an error for invalid Viper text: %v", err)
			}
			foundValue, foundLayer := false, false
			for _, line := range strings.Split(out.String(), "\n") {
				fields := strings.Fields(line)
				if tc.name == "get" {
					if reflect.DeepEqual(fields, []string{"Value", raw}) {
						foundValue = true
					}
					if reflect.DeepEqual(fields, []string{"From", "viper"}) {
						foundLayer = true
					}
				} else if len(fields) >= 3 && fields[0] == "count" {
					foundValue = fields[1] == raw
					foundLayer = fields[2] == "viper"
				}
			}
			if !foundValue || !foundLayer {
				t.Errorf("text report must show raw count %q from viper:\n%s", raw, out.String())
			}
		})
	}
}

func resolution46String(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// yass: settings@ConfigCommand::RETURN[15]#b21c48b4
// yass: settings@ConfigCommand::SIDE-EFFECT[4]#8b2f5f76
func TestConfigParameterResolution46InvalidSourceSilent(t *testing.T) {
	for _, mode := range []string{"bare", "list", "get"} {
		t.Run(mode, func(t *testing.T) {
			src := newRecSource(map[string]any{
				"resolution46.text": []any{1}, "resolution46.count": 1.5, "resolution46.wide": "huge",
				"resolution46.ratio": "many", "resolution46.enabled": 1, "resolution46.tags": []any{"a", 1}, "resolution46.delay": 30,
			})
			logger, buf, mu := captureLogger()
			defaultLogger, defaultBuf, defaultMu := captureLogger()
			old := slog.Default()
			slog.SetDefault(defaultLogger)
			defer slog.SetDefault(old)
			root, _ := resolution46Build(t, nil, WithSource(src), WithLogger(logger))
			want := []any{"annotation", float64(7), float64(8), 1.25, true, []any{}, "2s"}
			for i, key := range resolution46Keys {
				args := []string{"config"}
				if mode == "list" {
					args = append(args, "list")
				}
				if mode == "get" {
					args = append(args, "get", key)
				}
				resolution46Check(t, resolution46Report(t, root, args...), key, want[i], "default")
			}
			mu.Lock()
			if buf.Len() != 0 {
				t.Errorf("report logged rejected Source values: %s", buf.String())
			}
			mu.Unlock()
			defaultMu.Lock()
			if defaultBuf.Len() != 0 {
				t.Errorf("report used default logger: %s", defaultBuf.String())
			}
			defaultMu.Unlock()
			// Reporting must not consume the dispatch warning deduplication state.
			root.SetArgs([]string{"resolution46-serve"})
			if err := root.Execute(); err != nil {
				t.Fatal(err)
			}
			mu.Lock()
			logged := buf.String()
			mu.Unlock()
			for _, key := range resolution46Keys {
				if !strings.Contains(logged, "source_key=resolution46."+key) {
					t.Errorf("later dispatch did not log invalid source key %s: %s", key, logged)
				}
			}
		})
	}
}

// resolution46Source records lifecycle calls independently of its local cache.
type resolution46Source struct {
	*recSource
	subscriptions, loads, waits, writes int
}

func (s *resolution46Source) OnChange(fn func([]string)) func() {
	s.subscriptions++
	return s.recSource.OnChange(fn)
}
func (s *resolution46Source) Load(context.Context) error { s.loads++; return nil }
func (s *resolution46Source) Wait(context.Context) error { s.waits++; return nil }
func (s *resolution46Source) Set(key string, value any)  { s.writes++; s.recSource.Set(key, value) }

// yass: settings@ConfigCommand::SIDE-EFFECT[2]#fa92aa67
// yass: settings@ConfigCommand::SIDE-EFFECT[3]#d7b94bd8
// yass: settings@ConfigCommand::SIDE-EFFECT[5]#3722bfe2
// yass: settings@ConfigCommand::INVARIANT[4]#74deb237
// yass: settings@ConfigCommand::RETURN[15]#b21c48b4
// yass: settings@Source::INVARIANT[4]#23472bde
func TestConfigParameterResolution46ReportingIsReadOnly(t *testing.T) {
	src := &resolution46Source{recSource: newRecSource(map[string]any{"resolution46.count": 20, "resolution46.sentinel": 90})}
	reg := NewSettings()
	setting := DefineSetting(reg, "sentinel", SettingSpec[int]{Default: 80})
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	beforeFile := []byte("text: file-value\n")
	if err := os.WriteFile(path, beforeFile, 0o600); err != nil {
		t.Fatal(err)
	}
	root, v := resolution46Build(t, nil, WithSettings(reg), WithSource(src), WithConfigPaths(dir))
	beforeSubscriptions := src.subscriptions
	beforeSettings := reg.List()
	beforeViper := v.AllSettings()
	src.reset()
	for _, args := range [][]string{{"config"}, {"config", "list"}, {"config", "get", "count"}} {
		resolution46Check(t, resolution46Report(t, root, args...), "count", float64(20), "source")
	}
	if src.subscriptions != beforeSubscriptions || src.loads != 0 || src.waits != 0 || src.writes != 0 {
		t.Errorf("report performed lifecycle/write calls: subscriptions %d -> %d; load/wait/write %d/%d/%d", beforeSubscriptions, src.subscriptions, src.loads, src.waits, src.writes)
	}
	if src.lookedUp("resolution46.sentinel") {
		t.Error("report reloaded an unrelated setting")
	}
	if setting.Get() != 90 || !reflect.DeepEqual(reg.List(), beforeSettings) {
		t.Error("report changed resolved settings")
	}
	if !reflect.DeepEqual(v.AllSettings(), beforeViper) {
		t.Errorf("report changed viper values: %#v -> %#v", beforeViper, v.AllSettings())
	}
	if v.IsSet("count") {
		t.Error("report cached Source value in viper")
	}
	afterFile, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(beforeFile, afterFile) {
		t.Errorf("config file changed: %q, %v", afterFile, err)
	}
	if got, _ := src.Lookup("resolution46.count"); got != 20 {
		t.Errorf("Source mutated to %v", got)
	}

	// A new cache value must be read at reporting and dispatch time, never pinned.
	src.recSource.Set("resolution46.count", 21)
	resolution46Check(t, resolution46Report(t, root, "config", "get", "count"), "count", float64(21), "source")
	src.recSource.Set("resolution46.count", 22)
	resolution46Got = nil
	root.SetArgs([]string{"resolution46-serve"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if len(resolution46Got) != 7 || resolution46Got[1] != 22 {
		t.Errorf("later dispatch = %#v, want fresh count 22", resolution46Got)
	}
	// Removing the cache entry after reporting must restore the annotation default.
	src.recSource.Delete("resolution46.count")
	root.SetArgs([]string{"resolution46-serve"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if resolution46Got[1] != 7 {
		t.Errorf("deleted Source count dispatched %v, want 7", resolution46Got[1])
	}
}

// yass: settings@ConfigCommand::RETURN[15]#b21c48b4
func TestConfigParameterResolution46TypedSourceConversions(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  []any
		want []any
	}{
		{"native", []any{"native", int(12), int64(13), float64(2.5), false, []string{"a", "b"}, 1500 * time.Millisecond},
			[]any{"native", float64(12), float64(13), 2.5, false, []any{"a", "b"}, "1.5s"}},
		{"converted", []any{json.Number("42"), json.Number("12"), float64(13), int(2), " false ", []any{"a", "b"}, " 1500ms "},
			[]any{"42", float64(12), float64(13), float64(2), false, []any{"a", "b"}, "1.5s"}},
		{"zero", []any{false, float64(0), int(0), json.Number("0"), false, "", time.Duration(0)},
			[]any{"false", float64(0), float64(0), float64(0), false, []any{}, "0s"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vals := map[string]any{}
			for i, key := range resolution46Keys {
				vals["resolution46."+key] = tc.raw[i]
			}
			root, _ := resolution46Build(t, nil, WithSource(newRecSource(vals)))
			rows := resolution46Report(t, root, "config")
			for i, key := range resolution46Keys {
				resolution46Check(t, rows, key, tc.want[i], "source")
			}
		})
	}
}

// yass: settings@ConfigCommand::RETURN[15]#b21c48b4
func TestConfigParameterResolution46EmptyEnvironment(t *testing.T) {
	for _, allow := range []bool{false, true} {
		t.Run(strconv.FormatBool(allow), func(t *testing.T) {
			root, _ := resolution46Build(t, nil, WithAllowEmptyEnv(allow))
			want := []any{"annotation", float64(7), float64(8), 1.25, true, []any{}, "2s"}
			layer := "default"
			if allow {
				want = []any{"", float64(0), float64(0), float64(0), false, []any{}, "0s"}
				layer = "env"
			}
			rows := resolution46Report(t, root, "config")
			for i, key := range resolution46Keys {
				resolution46Check(t, rows, key, want[i], layer)
			}
		})
	}
}

// yass: settings@ConfigCommand::RETURN[15]#b21c48b4
// yass: settings@ConfigCommand::SIDE-EFFECT[5]#3722bfe2
func TestConfigParameterResolution46ReadsCurrentViperAndEnvironment(t *testing.T) {
	root, v := resolution46Build(t, nil, WithSource(newRecSource(map[string]any{"resolution46.count": 20})))
	t.Setenv("RESOLUTION46_COUNT", "40")
	resolution46Check(t, resolution46Report(t, root, "config"), "count", float64(40), "env")
	t.Setenv("RESOLUTION46_COUNT", "41")
	resolution46Check(t, resolution46Report(t, root, "config"), "count", float64(41), "env")
	v.SetDefault("count", 60)
	t.Setenv("RESOLUTION46_COUNT", "")
	resolution46Check(t, resolution46Report(t, root, "config"), "count", float64(60), "viper")
	v.Set("count", 70)
	resolution46Check(t, resolution46Report(t, root, "config"), "count", float64(70), "viper")
	v.Set("count", 71)
	root.SetArgs([]string{"resolution46-serve"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if resolution46Got[1] != 71 {
		t.Errorf("later dispatch count = %v, want current override 71", resolution46Got[1])
	}
}

// yass: settings@ConfigCommand::SIDE-EFFECT[3]#d7b94bd8
func TestConfigParameterResolution46PreservesViperNestedConfig(t *testing.T) {
	root, v := resolution46Build(t, nil, writeConfig(t, "text:\n  code: eu\ncount: 30\n")...)
	keysBefore := v.AllKeys()
	sort.Strings(keysBefore)
	settingsBefore := v.AllSettings()

	_ = resolution46Report(t, root, "config", "get", "text")
	_ = resolution46Report(t, root, "config", "list")

	keysAfter := v.AllKeys()
	sort.Strings(keysAfter)
	if !reflect.DeepEqual(keysAfter, keysBefore) {
		t.Errorf("viper AllKeys changed: %v -> %v", keysBefore, keysAfter)
	}
	if settingsAfter := v.AllSettings(); !reflect.DeepEqual(settingsAfter, settingsBefore) {
		t.Errorf("viper AllSettings changed: %#v -> %#v", settingsBefore, settingsAfter)
	}
}
