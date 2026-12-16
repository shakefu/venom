package venom

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"os/exec"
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

// configTestApp declares a small registry and returns an App that adds the
// config command, with a config file setting worker.max and a source.
func configTestApp(t *testing.T, extra ...Option) (*Settings, *fakeSource, string, []Option) {
	t.Helper()
	reg := NewSettings()
	DefineSetting(reg, "worker.max", SettingSpec[int]{Default: 4, Desc: "how many workers may run at once"})
	DefineSetting(reg, "worker.memory", SettingSpec[string]{Default: "512MiB", Desc: "memory limit of one worker"})
	DefineSetting(reg, "poll.interval", SettingSpec[time.Duration]{Default: 10 * time.Second, Desc: "how often to poll"})
	DefineSetting(reg, "role", SettingSpec[string]{Default: "host", Desc: "process role", Validate: OneOf("host", "worker")})
	DefineSetting(reg, "store.password", SettingSpec[string]{Desc: "store password", Secret: true})
	DefineSetting(reg, "note", SettingSpec[string]{Desc: "free text"})

	dir := t.TempDir()
	cfgFile := filepath.Join(dir, ".myapp.yaml")
	if err := os.WriteFile(cfgFile, []byte("worker:\n  max: 16\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	src := newFakeSource()
	src.vals["myapp.worker.memory"] = "1GiB"
	o := append([]Option{
		WithName("myapp"), WithConfigPaths(dir), WithSettings(reg), WithSource(src),
		WithConfigCommand(""),
	}, extra...)
	return reg, src, cfgFile, o
}

// runConfig builds the App and dispatches args through the cobra root,
// returning standard output and the error.
func runConfig(t *testing.T, o []Option, args ...string) (string, error) {
	t.Helper()
	root, _, err := New(o...).Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(io.Discard)
	root.SetArgs(args)
	err = root.Execute()
	return out.String(), err
}

// TestConfigCommandOptIn checks that the command appears only when asked
// for, under the default or the given name.
//
// yass: settings@ConfigCommand::INPUT[1]#51402f93
// yass: settings@ConfigCommand::INPUT[2]#c39cd5c5
// yass: settings@ConfigCommand::INPUT[3]#d50340a7
// yass: settings@ConfigCommand::INPUT[7]#2df568a1
// yass: settings@ConfigCommand::INVARIANT[1]#81f2311a
// yass: root@Venom::RETURN[19]#3db97208
func TestConfigCommandOptIn(t *testing.T) {
	reg := NewSettings()
	root, _, err := New(WithName("myapp"), WithConfigPaths(t.TempDir()), WithSettings(reg)).Build()
	if err != nil {
		t.Fatal(err)
	}
	if got := len(root.Commands()); got != 0 {
		t.Errorf("without the option the root has %d commands, want 0", got)
	}
	if ConfigCommand(root) != nil {
		t.Error("ConfigCommand found a command without the option")
	}
	if ConfigCommand(nil) != nil {
		t.Error("ConfigCommand(nil) is not nil")
	}

	for name, want := range map[string]string{"": "config", "settings": "settings", " config": "config", "settings\t\n": "settings"} {
		root, _, err := New(WithName("myapp"), WithConfigPaths(t.TempDir()), WithSettings(reg), WithConfigCommand(name)).Build()
		if err != nil {
			t.Fatal(err)
		}
		c := ConfigCommand(root)
		if c == nil || c.Name() != want || c.Parent() != root {
			t.Errorf("WithConfigCommand(%q): ConfigCommand = %v, want top-level %q", name, c, want)
		}
	}
}

func configClashCmd(ctx context.Context) error { return nil }
func configClashSub(ctx context.Context) error { return nil }

// TestConfigCommandCollision checks every way the name can clash.
//
// yass: settings@ConfigCommand::ERROR[1]#17702526
// yass: settings@ConfigCommand::ERROR[2]#e636757d
// yass: settings@ConfigCommand::ERROR[3]#6561f853
// yass: settings@ConfigCommand::ERROR[8]#a60b0568
// yass: settings@ConfigCommand::INPUT[7]#2df568a1
// yass: runtime@App.Build::ERROR[3]#a2521731
func TestConfigCommandCollision(t *testing.T) {
	Register(&FuncMeta{FullName: funcName(configClashCmd), CommandPath: []string{"config"}})
	Register(&FuncMeta{FullName: funcName(configClashSub), CommandPath: []string{"setup", "show"}})
	reg := NewSettings()
	base := []Option{WithName("myapp"), WithConfigPaths(t.TempDir()), WithSettings(reg)}
	want := `venom: config command %q collides with an existing command`

	cases := []struct {
		name string
		opts []Option
		fns  []any
		key  string
	}{
		{"registered command", []Option{WithConfigCommand("")}, []any{configClashCmd}, "config"},
		{"placeholder", []Option{WithConfigCommand("setup")}, []any{configClashSub}, "setup"},
		{"reserved help", []Option{WithConfigCommand("help")}, nil, "help"},
		{"reserved completion", []Option{WithConfigCommand("completion")}, nil, "completion"},
		{"reserved help after trimming", []Option{WithConfigCommand("help ")}, nil, "help"},
		{"registered command after trimming", []Option{WithConfigCommand(" config")}, []any{configClashCmd}, "config"},
		{"extension aliases it", []Option{WithConfigCommand(""), WithCobra(func(root *cobra.Command) error {
			root.AddCommand(&cobra.Command{Use: "admin", Aliases: []string{"config"}})
			return nil
		})}, nil, "config"},
		{"extension adds another", []Option{WithConfigCommand(""), WithCobra(func(root *cobra.Command) error {
			root.AddCommand(&cobra.Command{Use: "config"})
			return nil
		})}, nil, "config"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root, v, err := New(append(append([]Option{}, base...), tc.opts...)...).Build(tc.fns...)
			if err == nil || err.Error() != strings.ReplaceAll(want, "%q", `"`+tc.key+`"`) {
				t.Fatalf("Build error = %v, want collision for %q", err, tc.key)
			}
			if root != nil || v != nil {
				t.Error("Build returned artifacts with the collision error")
			}
		})
	}

	// An extension that replaces the built-in is not a collision.
	_, _, err := New(append(append([]Option{}, base...), WithConfigCommand(""), WithCobra(func(root *cobra.Command) error {
		root.RemoveCommand(ConfigCommand(root))
		root.AddCommand(&cobra.Command{Use: "config"})
		return nil
	}))...).Build()
	if err != nil {
		t.Errorf("replacing the built-in: %v", err)
	}
	// The same name lower in the tree is not a collision.
	if _, _, err := New(append(append([]Option{}, base...), WithConfigCommand("show"))...).Build(configClashSub); err != nil {
		t.Errorf("nested command named show: %v", err)
	}
}

// TestConfigCommandListText checks the text header and table. The App passes
// no function, so the report holds no plain parameter and the table is the
// five-column one, byte for byte, with no COMMAND column.
//
// yass: settings@ConfigCommand::INPUT[4]#e07d08b8
// yass: settings@ConfigCommand::RETURN[1]#5657a40f
// yass: settings@ConfigCommand::RETURN[3]#2b2f92e9
// yass: settings@ConfigCommand::RETURN[4]#1194eaba
// yass: settings@ConfigCommand::RETURN[5]#e0e6db65
// yass: settings@ConfigCommand::RETURN[7]#80bdf3e6
// yass: settings@ConfigCommand::RETURN[8]#aea65c84
// yass: settings@ConfigCommand::RETURN[22]#8d567444
// yass: settings@ConfigCommand::INVARIANT[3]#098af8a6
func TestConfigCommandListText(t *testing.T) {
	_, _, cfgFile, o := configTestApp(t)
	t.Setenv("MYAPP_STORE_PASSWORD", "hunter2")

	out, err := runConfig(t, o, "config", "list")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(cfgFile)
	want := "Config file: " + cfgFile + "\n" +
		"Search paths: " + dir + " (config name .myapp)\n" +
		"\n" +
		"KEY             VALUE  FROM     ENV                   DESCRIPTION\n" +
		"note            \"\"     default  MYAPP_NOTE            free text\n" +
		"poll.interval   10s    default  MYAPP_POLL_INTERVAL   how often to poll\n" +
		"role            host   default  MYAPP_ROLE            process role\n" +
		"store.password  ****   env      MYAPP_STORE_PASSWORD  store password\n" +
		"worker.max      16     config   MYAPP_WORKER_MAX      how many workers may run at once\n" +
		"worker.memory   1GiB   source   MYAPP_WORKER_MEMORY   memory limit of one worker\n"
	if out != want {
		t.Errorf("config list:\n%s\nwant:\n%s", out, want)
	}
	if strings.Contains(out, "hunter2") {
		t.Error("secret value leaked")
	}

	bare, err := runConfig(t, o, "config")
	if err != nil || bare != out {
		t.Errorf("bare config differs from config list (err %v):\n%s", err, bare)
	}
}

// TestConfigCommandNoConfigFile checks the header when no file was read and
// the default search paths apply.
//
// yass: settings@ConfigCommand::RETURN[7]#80bdf3e6
// yass: settings@ConfigCommand::RETURN[8]#aea65c84
func TestConfigCommandNoConfigFile(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("HOME", t.TempDir())
	reg := NewSettings()
	DefineSetting(reg, "a", SettingSpec[int]{})
	o := []Option{WithName("myapp"), WithSettings(reg), WithConfigCommand("")}
	out, err := runConfig(t, o, "config")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, "Config file: none found\nSearch paths: ., $HOME (config name .myapp)\n\n") {
		t.Errorf("header:\n%s", out)
	}
	js, err := runConfig(t, o, "config", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(js), &doc); err != nil {
		t.Fatal(err)
	}
	if doc["config_file"] != "" || !reflect.DeepEqual(doc["search_paths"], []any{".", "$HOME"}) || doc["config_name"] != ".myapp" {
		t.Errorf("JSON header = %v", doc)
	}
}

// TestConfigCommandListJSON checks the JSON document for list and bare config.
//
// yass: settings@ConfigCommand::INPUT[5]#58fd112d
// yass: settings@ConfigCommand::RETURN[2]#b87354bc
// yass: settings@ConfigCommand::RETURN[3]#2b2f92e9
// yass: settings@ConfigCommand::RETURN[4]#1194eaba
// yass: settings@ConfigCommand::RETURN[5]#e0e6db65
func TestConfigCommandListJSON(t *testing.T) {
	_, _, cfgFile, o := configTestApp(t)
	t.Setenv("MYAPP_STORE_PASSWORD", "hunter2")
	for _, args := range [][]string{{"config", "--json"}, {"config", "list", "--json"}} {
		out, err := runConfig(t, o, args...)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(out, "\n") || !strings.Contains(out, "\n  \"config_file\"") {
			t.Errorf("%v: not two-space indented with a trailing newline:\n%s", args, out)
		}
		var doc struct {
			ConfigFile  string           `json:"config_file"`
			ConfigName  string           `json:"config_name"`
			SearchPaths []string         `json:"search_paths"`
			LoadError   *string          `json:"load_error"`
			Settings    []map[string]any `json:"settings"`
		}
		if err := json.Unmarshal([]byte(out), &doc); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		if doc.ConfigFile != cfgFile || doc.ConfigName != ".myapp" || len(doc.SearchPaths) != 1 || doc.LoadError != nil {
			t.Errorf("%v: header = %+v", args, doc)
		}
		if len(doc.Settings) != 6 {
			t.Fatalf("%v: %d settings, want 6", args, len(doc.Settings))
		}
		byKey := map[string]map[string]any{}
		for _, s := range doc.Settings {
			byKey[s["key"].(string)] = s
		}
		poll := byKey["poll.interval"]
		if poll["value"] != "10s" || poll["default"] != "10s" || poll["type"] != "time.Duration" {
			t.Errorf("poll.interval = %v, want durations as text", poll)
		}
		max := byKey["worker.max"]
		if max["value"] != float64(16) || max["default"] != float64(4) || max["layer"] != "config" {
			t.Errorf("worker.max = %v", max)
		}
		pw := byKey["store.password"]
		if pw["value"] != "****" || pw["secret"] != true || pw["layer"] != "env" || pw["default"] != "" {
			t.Errorf("store.password = %v", pw)
		}
		mem := byKey["worker.memory"]
		want := map[string]any{
			"key": "worker.memory", "env": "MYAPP_WORKER_MEMORY", "config_key": "worker.memory",
			"source_key": "myapp.worker.memory", "type": "string", "description": "memory limit of one worker",
			"default": "512MiB", "value": "1GiB", "layer": "source", "secret": false,
		}
		if !reflect.DeepEqual(mem, want) {
			t.Errorf("worker.memory = %v\nwant %v", mem, want)
		}
		if strings.Contains(out, "hunter2") {
			t.Error("secret value leaked")
		}
	}
}

// TestConfigCommandGet checks one setting by setting key and by source key.
//
// yass: settings@ConfigCommand::INPUT[6]#0ccab515
// yass: settings@ConfigCommand::RETURN[1]#5657a40f
// yass: settings@ConfigCommand::RETURN[2]#b87354bc
// yass: settings@ConfigCommand::RETURN[6]#ef2e7c93
// yass: settings@ConfigCommand::ERROR[4]#1ea2f98e
func TestConfigCommandGet(t *testing.T) {
	_, _, cfgFile, o := configTestApp(t, WithSourcePrefix("svc"))
	want := "Config file: " + cfgFile + "\n" +
		"Search paths: " + filepath.Dir(cfgFile) + " (config name .myapp)\n" +
		"\n" +
		"Key          worker.max\n" +
		"Env          MYAPP_WORKER_MAX\n" +
		"Config key   worker.max\n" +
		"Source key   svc.worker.max\n" +
		"Type         int\n" +
		"Description  how many workers may run at once\n" +
		"Default      4\n" +
		"Value        16\n" +
		"From         config\n" +
		"Secret       false\n"
	for _, key := range []string{"worker.max", "svc.worker.max"} {
		out, err := runConfig(t, o, "config", "get", key)
		if err != nil {
			t.Fatal(err)
		}
		if out != want {
			t.Errorf("get %s:\n%s\nwant:\n%s", key, out, want)
		}
	}

	out, err := runConfig(t, o, "config", "get", "worker.max", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		ConfigFile string         `json:"config_file"`
		Setting    map[string]any `json:"setting"`
		Settings   any            `json:"settings"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.ConfigFile != cfgFile || doc.Setting["source_key"] != "svc.worker.max" || doc.Setting["value"] != float64(16) || doc.Settings != nil {
		t.Errorf("get --json = %s", out)
	}

	out, err = runConfig(t, o, "config", "get", "nope")
	if !errors.Is(err, ErrUnknownSetting) || out != "" {
		t.Errorf("get nope: %v, output %q; want ErrUnknownSetting and no output", err, out)
	}
}

// TestConfigCommandCheck checks accepted and rejected values in both forms.
//
// yass: settings@ConfigCommand::INPUT[6]#0ccab515
// yass: settings@ConfigCommand::RETURN[11]#f1c727d2
// yass: settings@ConfigCommand::ERROR[10]#1546bb4c
// yass: settings@ConfigCommand::ERROR[5]#ebaa026e
// yass: settings@ConfigCommand::ERROR[6]#f2705536
func TestConfigCommandCheck(t *testing.T) {
	_, _, _, o := configTestApp(t)

	out, err := runConfig(t, o, "config", "check", "role", "worker")
	if err != nil || out != "role: value accepted\n" {
		t.Errorf("check role worker: %q, %v", out, err)
	}
	out, err = runConfig(t, o, "config", "check", "myapp.role", "worker")
	if err != nil || out != "role: value accepted\n" {
		t.Errorf("check by source key: %q, %v", out, err)
	}

	out, err = runConfig(t, o, "config", "check", "role", "bogus")
	if err == nil || !strings.Contains(err.Error(), `"bogus" is not one of`) || out != "" {
		t.Errorf("check role bogus: %q, %v", out, err)
	}
	out, err = runConfig(t, o, "config", "check", "store.password", "x")
	if err != nil {
		t.Errorf("check store.password x: %v", err)
	}
	out, err = runConfig(t, o, "config", "check", "nope", "x")
	if !errors.Is(err, ErrUnknownSetting) || out != "" {
		t.Errorf("check nope: %q, %v", out, err)
	}

	var res map[string]any
	out, err = runConfig(t, o, "config", "check", "role", "worker", "--json")
	if err != nil || json.Unmarshal([]byte(out), &res) != nil || !reflect.DeepEqual(res, map[string]any{"key": "role", "ok": true}) {
		t.Errorf("check --json accepted: %s, %v", out, err)
	}
	out, err = runConfig(t, o, "config", "check", "role", "bogus", "--json")
	res = nil
	if err == nil || json.Unmarshal([]byte(out), &res) != nil || res["ok"] != false || res["key"] != "role" || res["error"] != err.Error() {
		t.Errorf("check --json rejected: %s, %v", out, err)
	}
	out, err = runConfig(t, o, "config", "check", "nope", "x", "--json")
	res = nil
	if !errors.Is(err, ErrUnknownSetting) || json.Unmarshal([]byte(out), &res) != nil || res["ok"] != false || res["key"] != "nope" {
		t.Errorf("check --json unknown: %s, %v", out, err)
	}
}

// TestConfigCommandArgs checks argument counts and unknown subcommands.
//
// yass: settings@ConfigCommand::INPUT[4]#e07d08b8
// yass: settings@ConfigCommand::ERROR[7]#9f5e6205
func TestConfigCommandArgs(t *testing.T) {
	_, _, _, o := configTestApp(t)
	for _, args := range [][]string{
		{"config", "bogus"}, {"config", "list", "x"}, {"config", "get"},
		{"config", "get", "a", "b"}, {"config", "check", "role"}, {"config", "check", "a", "b", "c"},
	} {
		out, err := runConfig(t, o, args...)
		if err == nil {
			t.Errorf("%v: no error", args)
		}
		if strings.Contains(out, "Config file:") || strings.Contains(out, "accepted") {
			t.Errorf("%v: wrote a report:\n%s", args, out)
		}
	}
	if _, err := runConfig(t, o, "config", "bogus"); err == nil || !strings.Contains(err.Error(), `unknown command "bogus"`) {
		t.Errorf("config bogus: %v, want unknown command", err)
	}
}

// TestConfigCommandDeferredLoadError checks that config works, reports the
// load error and derives names under the App while ordinary commands stay
// blocked.
//
// yass: settings@ConfigCommand::RETURN[6]#ef2e7c93
// yass: settings@ConfigCommand::RETURN[9]#11d7ebd4
// yass: settings@ConfigCommand::INVARIANT[2]#cd7c67b8
// yass: settings@AppSettings::ERROR[10]#72350b50
// yass: settings@AppSettings::ERROR[12]#9cc1525e
func TestConfigCommandDeferredLoadError(t *testing.T) {
	Register(&FuncMeta{FullName: funcName(settingsRunCmd), CommandPath: []string{"settings-run"}})
	reg := NewSettings()
	DefineSetting(reg, "count", SettingSpec[int]{Desc: "a count"})
	t.Setenv("OTHER_COUNT", "many")
	var setRan bool
	o := []Option{
		WithName("other"), WithConfigPaths(t.TempDir()), WithSettings(reg), WithConfigCommand(""),
		WithCobra(func(root *cobra.Command) error {
			ConfigCommand(root).AddCommand(&cobra.Command{Use: "set", RunE: func(*cobra.Command, []string) error {
				setRan = true
				return nil
			}})
			return nil
		}),
	}
	root, _, err := New(o...).Build(settingsRunCmd)
	if err != nil {
		t.Fatal(err)
	}
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	root.SetArgs([]string{"settings-run"})
	if err := root.Execute(); err == nil || !strings.Contains(err.Error(), `"count" from env`) {
		t.Fatalf("settings-run: %v, want the deferred error", err)
	}

	out, err := runConfig(t, o, "config")
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	if !strings.Contains(out, "Load error: venom: setting \"count\" from env") {
		t.Errorf("config does not report the load error:\n%s", out)
	}
	if !strings.Contains(out, "OTHER_COUNT") {
		t.Errorf("env name not derived under the App:\n%s", out)
	}

	out, err = runConfig(t, o, "config", "get", "other.count", "--json")
	if err != nil {
		t.Fatalf("config get: %v", err)
	}
	var doc struct {
		LoadError *string        `json:"load_error"`
		Setting   map[string]any `json:"setting"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.LoadError == nil || !strings.Contains(*doc.LoadError, "many") || doc.Setting["env"] != "OTHER_COUNT" || doc.Setting["source_key"] != "other.count" {
		t.Errorf("get --json = %s", out)
	}
	if _, err := runConfig(t, o, "config", "check", "count", "3"); err != nil {
		t.Errorf("config check: %v", err)
	}
	if _, err := runConfig(t, o, "config", "set"); err != nil || !setRan {
		t.Errorf("extension subcommand: %v, ran=%v", err, setRan)
	}
}

// TestConfigCommandExtension checks that a WithCobra extension finds the
// built-in command and adds a subcommand that runs.
//
// yass: settings@ConfigCommand::SIDE-EFFECT[1]#2e4bbb80
// yass: settings@ConfigCommand::INVARIANT[1]#81f2311a
func TestConfigCommandExtension(t *testing.T) {
	var got []string
	_, _, _, o := configTestApp(t, WithCobra(func(root *cobra.Command) error {
		c := ConfigCommand(root)
		if c == nil || root.Commands()[0] != c {
			t.Error("config command missing when the extension ran")
			return nil
		}
		c.AddCommand(&cobra.Command{Use: "set KEY VALUE", Args: cobra.ExactArgs(2), RunE: func(_ *cobra.Command, args []string) error {
			got = args
			return nil
		}})
		return nil
	}))
	if _, err := runConfig(t, o, "config", "set", "role", "worker"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []string{"role", "worker"}) {
		t.Errorf("set ran with %v", got)
	}
}

// TestConfigCommandReadOnly checks that no subcommand writes the config file,
// the source or a value.
//
// yass: settings@ConfigCommand::SIDE-EFFECT[2]#fa92aa67
// yass: settings@ConfigCommand::SIDE-EFFECT[3]#d7b94bd8
func TestConfigCommandReadOnly(t *testing.T) {
	reg, src, cfgFile, o := configTestApp(t)
	before, err := os.ReadFile(cfgFile)
	if err != nil {
		t.Fatal(err)
	}
	stat, _ := os.Stat(cfgFile)
	root, v, err := New(o...).Build(cfgParamServe)
	if err != nil {
		t.Fatal(err)
	}
	listBefore := reg.List()
	keysBefore := v.AllKeys()
	sort.Strings(keysBefore)
	for _, args := range [][]string{
		{"config"}, {"config", "list", "--json"}, {"config", "get", "role"},
		{"config", "get", "port"}, {"config", "check", "role", "worker"}, {"config", "check", "worker.max", "99"},
	} {
		root.SetOut(io.Discard)
		root.SetErr(io.Discard)
		root.SetArgs(args)
		if err := root.Execute(); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
	after, _ := os.ReadFile(cfgFile)
	stat2, _ := os.Stat(cfgFile)
	if !bytes.Equal(before, after) || !stat.ModTime().Equal(stat2.ModTime()) {
		t.Error("config file changed")
	}
	if entries, _ := os.ReadDir(filepath.Dir(cfgFile)); len(entries) != 1 {
		t.Errorf("config dir holds %d files, want 1", len(entries))
	}
	if !reflect.DeepEqual(src.vals, map[string]any{"myapp.worker.memory": "1GiB"}) {
		t.Errorf("source changed: %v", src.vals)
	}
	if !reflect.DeepEqual(reg.List(), listBefore) {
		t.Error("resolved values changed")
	}
	keysAfter := v.AllKeys()
	sort.Strings(keysAfter)
	if !reflect.DeepEqual(keysAfter, keysBefore) {
		t.Errorf("viper keys changed: %v -> %v", keysBefore, keysAfter)
	}
}

type stringerVal struct{ n int }

func (s stringerVal) String() string { return "n=" + string(rune('0'+s.n)) }

// TestConfigValueFormat checks the text and JSON value formats, including
// control characters and nil pointers whose String would dereference them.
//
// yass: settings@ConfigCommand::RETURN[3]#2b2f92e9
func TestConfigValueFormat(t *testing.T) {
	for _, tc := range []struct {
		in   any
		text string
		js   string
	}{
		{"", `""`, `""`},
		{"x", "x", `"x"`},
		{nil, "<nil>", "null"},
		{3, "3", "3"},
		{true, "true", "true"},
		{90 * time.Second, "1m30s", `"1m30s"`},
		{[]string{"a", "b"}, "[a b]", `["a","b"]`},
		{time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), "2026-01-02 03:04:05 +0000 UTC", `"2026-01-02T03:04:05Z"`},
		{stringerVal{4}, "n=4", `"n=4"`},
		{make(chan int), "", ""},
		{redactionMarker, "****", `"****"`},
		{"a\tb\nc", `"a\tb\nc"`, `"a\tb\nc"`},
		{(*url.URL)(nil), "<nil>", "null"},
		{(*stringerVal)(nil), "<nil>", "null"},
	} {
		if _, isChan := tc.in.(chan int); isChan {
			if got, ok := jsonValue(tc.in).(string); !ok || got == "" {
				t.Errorf("jsonValue(chan) = %v, want its fmt.Sprint text", jsonValue(tc.in))
			}
			continue
		}
		if got := textValue(tc.in); got != tc.text {
			t.Errorf("textValue(%#v) = %q, want %q", tc.in, got, tc.text)
		}
		b, err := json.Marshal(jsonValue(tc.in))
		if err != nil || string(b) != tc.js {
			t.Errorf("jsonValue(%#v) = %s (%v), want %s", tc.in, b, err, tc.js)
		}
	}
}

// TestConfigCommandNameInvalid checks that a name cobra could not dispatch to
// as one word fails preparation.
//
// yass: settings@ConfigCommand::ERROR[9]#2d764f62
// yass: runtime@App.Build::ERROR[3]#a2521731
func TestConfigCommandNameInvalid(t *testing.T) {
	for _, name := range []string{"help me", "   ", "a\tb", "-x", "con\x1bfig"} {
		root, v, err := New(WithName("myapp"), WithConfigPaths(t.TempDir()), WithSettings(NewSettings()), WithConfigCommand(name)).Build()
		want := "venom: config command name " + strconv.Quote(name) + " is not a single command word"
		if err == nil || err.Error() != want {
			t.Errorf("WithConfigCommand(%q): Build error = %v, want %q", name, err, want)
		}
		if root != nil || v != nil {
			t.Errorf("WithConfigCommand(%q): Build returned artifacts with the error", name)
		}
	}
}

// executeChildEnv names the variable that makes this test binary act as a
// program calling App.Execute, so a test can observe its exit code.
const executeChildEnv = "VENOM_TEST_CONFIG_EXECUTE"

// TestConfigCommandExecuteError checks that Execute prints a config command
// preparation error once to standard error and exits non-zero. Execute calls
// os.Exit, so the test runs itself again as a child process.
//
// yass: runtime@App.Execute::ERROR[4]#bb92f922
// yass: settings@ConfigCommand::ERROR[1]#17702526
func TestConfigCommandExecuteError(t *testing.T) {
	if mode := os.Getenv(executeChildEnv); mode != "" {
		Register(&FuncMeta{FullName: funcName(configClashCmd), CommandPath: []string{"config"}})
		name := ""
		if mode == "invalid" {
			name = "help me"
		}
		os.Args = []string{"myapp"}
		New(WithName("myapp"), WithConfigPaths(t.TempDir()), WithSettings(NewSettings()), WithConfigCommand(name)).Execute(configClashCmd)
		os.Exit(0) // not reached: Execute exits on the error
	}
	for mode, want := range map[string]string{
		"collision": `venom: config command "config" collides with an existing command` + "\n",
		"invalid":   `venom: config command name "help me" is not a single command word` + "\n",
	} {
		cmd := exec.Command(os.Args[0], "-test.run=^TestConfigCommandExecuteError$")
		cmd.Env = append(os.Environ(), executeChildEnv+"="+mode)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
			t.Errorf("%s: exit = %v, want exit status 1", mode, err)
		}
		if stderr.String() != want {
			t.Errorf("%s: stderr = %q, want %q", mode, stderr.String(), want)
		}
		if stdout.Len() != 0 {
			t.Errorf("%s: stdout = %q, want nothing", mode, stdout.String())
		}
	}
}

// TestConfigCommandSearchPaths checks that the header reports the search
// paths venom configured and the file viper read, even when an extension
// pointed viper at another directory.
//
// yass: settings@ConfigCommand::RETURN[7]#80bdf3e6
// yass: settings@ConfigCommand::RETURN[8]#aea65c84
// yass: settings@ConfigCommand::RETURN[12]#8559d91b
func TestConfigCommandSearchPaths(t *testing.T) {
	configured, extra := t.TempDir(), t.TempDir()
	extraFile := filepath.Join(extra, ".myapp.yaml")
	if err := os.WriteFile(extraFile, []byte("a: 7\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	reg := NewSettings()
	DefineSetting(reg, "a", SettingSpec[int]{})
	o := []Option{
		WithName("myapp"), WithConfigPaths(configured), WithSettings(reg), WithConfigCommand(""),
		WithViper(func(v *viper.Viper) error {
			v.AddConfigPath(extra)
			return v.ReadInConfig()
		}),
	}
	out, err := runConfig(t, o, "config")
	if err != nil {
		t.Fatal(err)
	}
	want := "Config file: " + extraFile + "\nSearch paths: " + configured + " (config name .myapp)\n\n"
	if !strings.HasPrefix(out, want) {
		t.Errorf("header:\n%s\nwant prefix:\n%s", out, want)
	}
	if strings.Contains(out, "Search paths: "+configured+", ") {
		t.Errorf("an extension's directory is listed:\n%s", out)
	}
}

// TestConfigCommandTextCells checks that tabs, newlines and escape bytes in a
// value or description stay inside one quoted cell in text and raw in JSON,
// in the five-column table of a report that holds no plain parameter.
//
// yass: settings@ConfigCommand::RETURN[1]#5657a40f
// yass: settings@ConfigCommand::RETURN[2]#b87354bc
// yass: settings@ConfigCommand::RETURN[3]#2b2f92e9
// yass: settings@ConfigCommand::RETURN[13]#716fa9e8
// yass: settings@ConfigCommand::RETURN[22]#8d567444
func TestConfigCommandTextCells(t *testing.T) {
	reg := NewSettings()
	DefineSetting(reg, "note", SettingSpec[string]{Desc: "free\ttext"})
	DefineSetting(reg, "zone", SettingSpec[string]{Default: "\x1b[31mred", Desc: "plain"})
	t.Setenv("MYAPP_NOTE", "a\tb\nc")
	o := []Option{WithName("myapp"), WithConfigPaths(t.TempDir()), WithSettings(reg), WithConfigCommand("")}

	out, err := runConfig(t, o, "config", "list")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	rows := lines[3:]
	if len(rows) != 3 {
		t.Fatalf("list wrote %d table lines, want 3:\n%s", len(rows), out)
	}
	wantRows := []string{
		"KEY   VALUE          FROM     ENV         DESCRIPTION",
		`note  "a\tb\nc"      env      MYAPP_NOTE  "free\ttext"`,
		`zone  "\x1b[31mred"  default  MYAPP_ZONE  plain`,
	}
	if !reflect.DeepEqual(rows, wantRows) {
		t.Errorf("list table:\n%s\nwant:\n%s", strings.Join(rows, "\n"), strings.Join(wantRows, "\n"))
	}

	out, err = runConfig(t, o, "config", "get", "note")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"Description  \"free\\ttext\"\n", "Default      \"\"\n", "Value        \"a\\tb\\nc\"\n", "From         env\n"} {
		if !strings.Contains(out, line) {
			t.Errorf("get note lacks %q:\n%s", line, out)
		}
	}
	if n := strings.Count(out, "\n"); n != 13 {
		t.Errorf("get note wrote %d lines, want 13:\n%s", n, out)
	}

	out, err = runConfig(t, o, "config", "get", "note", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Setting map[string]any `json:"setting"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Setting["value"] != "a\tb\nc" || doc.Setting["description"] != "free\ttext" {
		t.Errorf("JSON is not raw: %v", doc.Setting)
	}
}

// TestConfigCommandCheckAfterFailedLoad checks that config check resolves KEY
// only by the names the App derives, not by a source key the registry kept
// from before the failed load.
//
// yass: settings@ConfigCommand::INPUT[6]#0ccab515
// yass: settings@ConfigCommand::ERROR[10]#1546bb4c
// yass: settings@ConfigCommand::ERROR[6]#f2705536
func TestConfigCommandCheckAfterFailedLoad(t *testing.T) {
	reg := NewSettings()
	DefineSetting(reg, "role", SettingSpec[string]{Default: "host", Validate: OneOf("host", "worker")})
	stale := reg.List()[0].SourceKey
	if stale == "e.role" || stale == "role" {
		t.Fatalf("pre-load source key %q equals a name the App derives", stale)
	}
	t.Setenv("E_ROLE", "bogus")
	o := []Option{WithName("e"), WithConfigPaths(t.TempDir()), WithSettings(reg), WithConfigCommand("")}
	if _, _, err := New(o...).Build(); err != nil {
		t.Fatal(err)
	}
	if reg.Err() == nil {
		t.Fatal("load did not fail")
	}

	out, err := runConfig(t, o, "config", "check", stale, "worker")
	if !errors.Is(err, ErrUnknownSetting) || out != "" {
		t.Errorf("check %s: %q, %v; want ErrUnknownSetting", stale, out, err)
	}
	out, err = runConfig(t, o, "config", "check", stale, "worker", "--json")
	var res map[string]any
	if !errors.Is(err, ErrUnknownSetting) || json.Unmarshal([]byte(out), &res) != nil || res["ok"] != false || res["key"] != stale || res["error"] != err.Error() {
		t.Errorf("check %s --json: %s, %v", stale, out, err)
	}
	for _, key := range []string{"role", "e.role"} {
		out, err := runConfig(t, o, "config", "check", key, "worker")
		if err != nil || out != "role: value accepted\n" {
			t.Errorf("check %s: %q, %v", key, out, err)
		}
	}
}
