package venom

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
)

// Commands whose plain parameters the config command reports (shakefu/venom#46).
func output46Serve(ctx context.Context, port int, host string, tags []string, timeout time.Duration, ratio float64, verbose bool, big int64, name string) error {
	return nil
}
func output46Migrate(ctx context.Context, port int, dryRun bool) error            { return nil }
func output46Alpha(ctx context.Context, port int) error                           { return nil }
func output46Live(ctx context.Context, workers *Setting[int], level string) error { return nil }
func output46Odd(ctx context.Context, odd map[string]int, keep string) error      { return nil }
func output46Secret(ctx context.Context, password string, pin int, token string, blank string) error {
	return nil
}
func output46Cells(ctx context.Context, note string, bad string) error { return nil }
func output46Dotted(ctx context.Context, svcPort int) error            { return nil }
func output46CtlCmd(ctx context.Context, mode string) error            { return nil }
func output46NoPlain(ctx context.Context, workers *Setting[int], odd map[string]int, who string) error {
	return nil
}

func init() {
	Register(&FuncMeta{
		FullName:    funcName(output46Serve),
		CommandPath: []string{"serve"},
		Params: []ParamMeta{
			{Name: "port", Type: "int", FlagName: "port", Default: "8080", Desc: "listen port"},
			{Name: "host", Type: "string", FlagName: "host", Default: "localhost", Desc: "bind host"},
			{Name: "tags", Type: "[]string", FlagName: "tags", Default: "ignored", Desc: "tags to add"},
			{Name: "timeout", Type: "time.Duration", FlagName: "timeout", Default: "5s", Desc: "how long to wait"},
			{Name: "ratio", Type: "float64", FlagName: "ratio", Default: "1.5", Desc: "a ratio"},
			{Name: "verbose", Type: "bool", FlagName: "verbose", Default: "true", Desc: "talk more"},
			{Name: "big", Type: "int64", FlagName: "big", Default: "42", Desc: "a big number"},
		},
		PositionalArgs: []PositionalArgMeta{
			{Name: "name", Type: "string", Position: 0, Cardinality: ArgOptional, Default: "anon", Desc: "who"},
		},
	})
	Register(&FuncMeta{
		FullName:    funcName(output46Migrate),
		CommandPath: []string{"db", "migrate"},
		Params: []ParamMeta{
			{Name: "port", Type: "int", FlagName: "port", Default: "5432", Desc: "database port"},
			{Name: "dryRun", Type: "bool", FlagName: "dry-run", Desc: "only print"},
		},
	})
	Register(&FuncMeta{
		FullName:    funcName(output46Alpha),
		CommandPath: []string{"alpha"},
		Params:      []ParamMeta{{Name: "port", Type: "int", FlagName: "port", Default: "1"}},
	})
	Register(&FuncMeta{
		FullName:    funcName(output46Live),
		CommandPath: []string{"live-cmd"},
		Params: []ParamMeta{
			{Name: "workers", Type: "int", FlagName: "workers", Default: "3", Desc: "how many workers", Live: true},
			{Name: "level", Type: "string", FlagName: "level", Default: "info", Desc: "log level"},
		},
	})
	Register(&FuncMeta{
		FullName:    funcName(output46Odd),
		CommandPath: []string{"odd"},
		Params: []ParamMeta{
			{Name: "odd", Type: "map[string]int", FlagName: "odd", Desc: "unsupported"},
			{Name: "keep", Type: "string", FlagName: "keep", Default: "k"},
		},
	})
	Register(&FuncMeta{
		FullName:    funcName(output46Secret),
		CommandPath: []string{"secret"},
		Params: []ParamMeta{
			{Name: "password", Type: "string", FlagName: "password", Default: "hunter2", Secret: true},
			{Name: "pin", Type: "int", FlagName: "pin", Secret: true},
			{Name: "token", Type: "string", FlagName: "token", Secret: true},
			{Name: "blank", Type: "string", FlagName: "blank", Secret: true},
		},
	})
	Register(&FuncMeta{
		FullName:    funcName(output46Cells),
		CommandPath: []string{"cells"},
		Params: []ParamMeta{
			{Name: "note", Type: "string", FlagName: "note", Default: "\x1b[31mred", Desc: "free\ttext"},
			{Name: "bad", Type: "string", FlagName: "bad", Desc: "bad\xffutf8"},
		},
	})
	// A hand-written flag name equal to another parameter's source key under
	// WithSourcePrefix("svc"): KEY then names it by key, not port by source key.
	Register(&FuncMeta{
		FullName:    funcName(output46Dotted),
		CommandPath: []string{"dotted"},
		Params:      []ParamMeta{{Name: "svcPort", Type: "int", FlagName: "svc.port", Default: "7"}},
	})
	// A command path whose words hold a tab and a newline.
	Register(&FuncMeta{
		FullName:    funcName(output46CtlCmd),
		CommandPath: []string{"ctl\tcmd", "sub\nx"},
		Params:      []ParamMeta{{Name: "mode", Type: "string", FlagName: "mode", Default: "on", Desc: "a mode"}},
	})
	// Only a live, an unsupported and a positional parameter: no plain one.
	Register(&FuncMeta{
		FullName:    funcName(output46NoPlain),
		CommandPath: []string{"no-plain"},
		Params: []ParamMeta{
			{Name: "workers", Type: "int", FlagName: "workers", Default: "3", Desc: "how many workers", Live: true},
			{Name: "odd", Type: "map[string]int", FlagName: "odd"},
		},
		PositionalArgs: []PositionalArgMeta{{Name: "who", Type: "string", Position: 0, Cardinality: ArgOptional}},
	})
}

// output46Run builds an App over fns and dispatches args through the cobra
// root, returning standard output and the error.
func output46Run(t *testing.T, o []Option, fns []any, args ...string) (string, error) {
	t.Helper()
	root, _, err := New(o...).Build(fns...)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return output46Exec(root, args...)
}

// output46Exec dispatches args through a built root, returning standard
// output and the error.
func output46Exec(root *cobra.Command, args ...string) (string, error) {
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(io.Discard)
	root.SetArgs(args)
	err := root.Execute()
	return out.String(), err
}

// output46Opts returns the options of an App named myapp with its own
// registry, an empty config directory and the config command, plus extra.
func output46Opts(t *testing.T, reg *Settings, extra ...Option) []Option {
	t.Helper()
	return append([]Option{
		WithName("myapp"), WithConfigPaths(t.TempDir()), WithSettings(reg), WithConfigCommand(""),
	}, extra...)
}

// output46Table renders rows as the list table: text/tabwriter with cells
// padded by at least two spaces.
func output46Table(rows ...[]string) string {
	var b bytes.Buffer
	tw := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)
	for _, r := range rows {
		_, _ = io.WriteString(tw, strings.Join(r, "\t")+"\n")
	}
	_ = tw.Flush()
	return b.String()
}

// output46Header is the header row of a list table that holds at least one
// plain parameter; one that holds none has no COMMAND column.
var output46Header = []string{"KEY", "VALUE", "FROM", "ENV", "COMMAND", "DESCRIPTION"}

// output46Body returns the text report after the header's empty line.
func output46Body(t *testing.T, out string) string {
	t.Helper()
	i := strings.Index(out, "\n\n")
	if i < 0 {
		t.Fatalf("no empty line after the header:\n%s", out)
	}
	return out[i+2:]
}

// output46Doc is the JSON document of bare config, list and get.
type output46Doc struct {
	ConfigFile  string           `json:"config_file"`
	ConfigName  string           `json:"config_name"`
	SearchPaths []string         `json:"search_paths"`
	LoadError   *string          `json:"load_error"`
	Settings    []map[string]any `json:"settings"`
	Setting     map[string]any   `json:"setting"`
	Parameters  []map[string]any `json:"parameters"`
}

// output46JSON decodes out into the document and the set of its top-level
// fields.
func output46JSON(t *testing.T, out string) (output46Doc, map[string]json.RawMessage) {
	t.Helper()
	var doc output46Doc
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(out), &raw); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return doc, raw
}

// output46Param is a parameter object as ConfigJSONOutput describes it,
// decoded by encoding/json.
func output46Param(key, command, typ, desc string, def, value any, layer string, secret bool) map[string]any {
	return map[string]any{
		"key": key, "command": command, "env": "MYAPP_" + strings.ToUpper(strings.ReplaceAll(key, "-", "_")),
		"config_key": key, "source_key": "myapp." + key, "type": typ, "description": desc,
		"default": def, "value": value, "layer": layer, "secret": secret,
	}
}

// output46Fixture is the App the list tests share: settings cache and zone,
// a config file setting host, MYAPP_TIMEOUT in the environment and
// myapp.ratio in the Source.
func output46Fixture(t *testing.T) []Option {
	t.Helper()
	reg := NewSettings()
	DefineSetting(reg, "cache", SettingSpec[int]{Default: 1, Desc: "cache size"})
	DefineSetting(reg, "zone", SettingSpec[string]{Default: "eu", Desc: "zone name"})
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".myapp.yaml"), []byte("host: example.org\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MYAPP_TIMEOUT", "1m")
	src := newFakeSource()
	src.vals["myapp.ratio"] = 2.5
	return []Option{WithName("myapp"), WithConfigPaths(dir), WithSettings(reg), WithSource(src), WithConfigCommand("")}
}

// TestConfigParameterOutput46ListText checks the text table of bare config
// and config list: the COMMAND column, one row per setting and per plain
// parameter of each function, every field, sorted by key and then command,
// and no positional argument.
//
// yass: settings@ConfigCommand::RETURN[1]#5657a40f
// yass: settings@ConfigCommand::RETURN[3]#2b2f92e9
// yass: settings@ConfigCommand::RETURN[10]#27445afb
// yass: settings@ConfigCommand::RETURN[14]#0a46ee81
// yass: settings@ConfigCommand::RETURN[17]#b1cd708e
// yass: settings@ConfigCommand::RETURN[20]#46bba64f
// yass: root@Venom::RETURN[19]#3db97208
func TestConfigParameterOutput46ListText(t *testing.T) {
	o := output46Fixture(t)
	fns := []any{output46Serve, output46Migrate}
	out, err := output46Run(t, o, fns, "config", "list")
	if err != nil {
		t.Fatal(err)
	}
	want := output46Table(
		output46Header,
		[]string{"big", "42", "default", "MYAPP_BIG", "serve", "a big number"},
		[]string{"cache", "1", "default", "MYAPP_CACHE", "", "cache size"},
		[]string{"dry-run", "false", "default", "MYAPP_DRY_RUN", "db migrate", "only print"},
		[]string{"host", "example.org", "config", "MYAPP_HOST", "serve", "bind host"},
		[]string{"port", "5432", "default", "MYAPP_PORT", "db migrate", "database port"},
		[]string{"port", "8080", "default", "MYAPP_PORT", "serve", "listen port"},
		[]string{"ratio", "2.5", "source", "MYAPP_RATIO", "serve", "a ratio"},
		[]string{"tags", "[]", "default", "MYAPP_TAGS", "serve", "tags to add"},
		[]string{"timeout", "1m0s", "env", "MYAPP_TIMEOUT", "serve", "how long to wait"},
		[]string{"verbose", "true", "default", "MYAPP_VERBOSE", "serve", "talk more"},
		[]string{"zone", "eu", "default", "MYAPP_ZONE", "", "zone name"},
	)
	if got := output46Body(t, out); got != want {
		t.Errorf("config list table:\n%s\nwant:\n%s", got, want)
	}
	if !strings.HasPrefix(out, "Config file: ") {
		t.Errorf("config list lost its header:\n%s", out)
	}
	if strings.Contains(out, "anon") || strings.Contains(out, "MYAPP_NAME") {
		t.Errorf("config list reports the positional argument name:\n%s", out)
	}

	bare, err := output46Run(t, o, fns, "config")
	if err != nil || bare != out {
		t.Errorf("bare config differs from config list (err %v):\n%s\nwant:\n%s", err, bare, out)
	}
}

// TestConfigParameterOutput46ListJSON checks the parameters array of bare
// config and config list --json: every field of each parameter object,
// values formatted as JSON, sorted by key and then command, beside an
// unchanged settings array.
//
// yass: settings@ConfigCommand::RETURN[2]#b87354bc
// yass: settings@ConfigCommand::RETURN[3]#2b2f92e9
// yass: settings@ConfigCommand::RETURN[10]#27445afb
// yass: settings@ConfigCommand::RETURN[14]#0a46ee81
// yass: settings@ConfigCommand::RETURN[17]#b1cd708e
func TestConfigParameterOutput46ListJSON(t *testing.T) {
	o := output46Fixture(t)
	fns := []any{output46Serve, output46Migrate}
	want := []map[string]any{
		output46Param("big", "serve", "int64", "a big number", float64(42), float64(42), "default", false),
		output46Param("dry-run", "db migrate", "bool", "only print", false, false, "default", false),
		output46Param("host", "serve", "string", "bind host", "localhost", "example.org", "config", false),
		output46Param("port", "db migrate", "int", "database port", float64(5432), float64(5432), "default", false),
		output46Param("port", "serve", "int", "listen port", float64(8080), float64(8080), "default", false),
		output46Param("ratio", "serve", "float64", "a ratio", 1.5, 2.5, "source", false),
		output46Param("tags", "serve", "[]string", "tags to add", []any{}, []any{}, "default", false),
		output46Param("timeout", "serve", "time.Duration", "how long to wait", "5s", "1m0s", "env", false),
		output46Param("verbose", "serve", "bool", "talk more", true, true, "default", false),
	}
	for _, args := range [][]string{{"config", "--json"}, {"config", "list", "--json"}} {
		out, err := output46Run(t, o, fns, args...)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		doc, raw := output46JSON(t, out)
		if _, ok := raw["parameters"]; !ok {
			t.Fatalf("%v: no parameters field:\n%s", args, out)
		}
		if len(doc.Parameters) != len(want) {
			t.Fatalf("%v: %d parameter objects, want %d:\n%s", args, len(doc.Parameters), len(want), out)
		}
		for i := range want {
			if !reflect.DeepEqual(doc.Parameters[i], want[i]) {
				t.Errorf("%v: parameters[%d] = %v\nwant %v", args, i, doc.Parameters[i], want[i])
			}
		}
		var keys []string
		for _, s := range doc.Settings {
			keys = append(keys, s["key"].(string))
		}
		if !reflect.DeepEqual(keys, []string{"cache", "zone"}) {
			t.Errorf("%v: settings = %v, want cache and zone only", args, keys)
		}
		for _, s := range doc.Settings {
			if _, ok := s["command"]; ok {
				t.Errorf("%v: setting object %v has a command field", args, s)
			}
		}
		if _, ok := raw["setting"]; ok {
			t.Errorf("%v: list carries a setting field:\n%s", args, out)
		}
		if strings.Contains(out, `"anon"`) || strings.Contains(out, `"MYAPP_NAME"`) {
			t.Errorf("%v: reports the positional argument name:\n%s", args, out)
		}
	}
}

// TestConfigParameterOutput46OrderSettingFirst checks that rows of equal
// key are sorted by command with a setting's empty command first, using a
// setting declared on the already-loaded registry with a parameter's key.
//
// yass: settings@ConfigCommand::RETURN[1]#5657a40f
// yass: settings@ConfigCommand::RETURN[10]#27445afb
// yass: settings@ConfigCommand::RETURN[20]#46bba64f
func TestConfigParameterOutput46OrderSettingFirst(t *testing.T) {
	reg := NewSettings()
	root, _, err := New(output46Opts(t, reg)...).Build(output46Serve, output46Migrate, output46Alpha)
	if err != nil {
		t.Fatal(err)
	}
	DefineSetting(reg, "port", SettingSpec[int]{Default: 9, Desc: "setting port"})
	out, err := output46Exec(root, "config", "list")
	if err != nil {
		t.Fatal(err)
	}
	var ports []string
	for _, line := range strings.Split(output46Body(t, out), "\n") {
		if strings.HasPrefix(line, "port ") {
			ports = append(ports, strings.Join(strings.Fields(line), " "))
		}
	}
	rows := strings.Split(output46Table(
		output46Header,
		[]string{"port", "9", "default", "MYAPP_PORT", "", "setting port"},
		[]string{"port", "1", "default", "MYAPP_PORT", "alpha", ""},
		[]string{"port", "5432", "default", "MYAPP_PORT", "db migrate", "database port"},
		[]string{"port", "8080", "default", "MYAPP_PORT", "serve", "listen port"},
	), "\n")
	var want []string
	for _, r := range rows[1:5] {
		want = append(want, strings.Join(strings.Fields(r), " "))
	}
	if !reflect.DeepEqual(ports, want) {
		t.Errorf("port rows:\n%s\nwant:\n%s\nin:\n%s", strings.Join(ports, "\n"), strings.Join(want, "\n"), out)
	}
}

// TestConfigParameterOutput46EmptyParameters checks that parameters is an
// empty JSON array, not null or missing, when no function has a plain
// parameter: no function at all, only live parameters and positionals.
//
// yass: settings@ConfigCommand::RETURN[2]#b87354bc
// yass: settings@ConfigCommand::RETURN[10]#27445afb
// yass: settings@ConfigCommand::RETURN[23]#73748cbf
func TestConfigParameterOutput46EmptyParameters(t *testing.T) {
	for name, fns := range map[string][]any{
		"no function":                      nil,
		"live, unsupported and positional": {output46NoPlain},
	} {
		o := output46Opts(t, NewSettings())
		for _, args := range [][]string{{"config", "--json"}, {"config", "list", "--json"}} {
			out, err := output46Run(t, o, fns, args...)
			if err != nil {
				t.Fatalf("%s %v: %v", name, args, err)
			}
			_, raw := output46JSON(t, out)
			if got := strings.TrimSpace(string(raw["parameters"])); got != "[]" {
				t.Errorf("%s %v: parameters = %q, want []:\n%s", name, args, got, out)
			}
			if !strings.Contains(out, "\n  \"parameters\": []") {
				t.Errorf("%s %v: parameters not written as an empty array:\n%s", name, args, out)
			}
		}
	}
}

// TestConfigParameterOutput46ExcludesLive checks that a live parameter is
// reported as the setting it declares, with an empty command, and never as a
// plain parameter row, while its function's plain parameter is.
//
// yass: settings@ConfigCommand::RETURN[18]#23875494
// yass: settings@ConfigCommand::RETURN[10]#27445afb
func TestConfigParameterOutput46ExcludesLive(t *testing.T) {
	o := output46Opts(t, NewSettings())
	fns := []any{output46Live}
	out, err := output46Run(t, o, fns, "config", "list")
	if err != nil {
		t.Fatal(err)
	}
	want := output46Table(
		output46Header,
		[]string{"level", "info", "default", "MYAPP_LEVEL", "live-cmd", "log level"},
		[]string{"workers", "3", "default", "MYAPP_WORKERS", "", "how many workers"},
	)
	if got := output46Body(t, out); got != want {
		t.Errorf("config list table:\n%s\nwant:\n%s", got, want)
	}

	out, err = output46Run(t, o, fns, "config", "list", "--json")
	if err != nil {
		t.Fatal(err)
	}
	doc, _ := output46JSON(t, out)
	if len(doc.Parameters) != 1 || doc.Parameters[0]["key"] != "level" || doc.Parameters[0]["command"] != "live-cmd" {
		t.Errorf("parameters = %v, want only level of live-cmd", doc.Parameters)
	}
	if len(doc.Settings) != 1 || doc.Settings[0]["key"] != "workers" {
		t.Errorf("settings = %v, want the live parameter workers", doc.Settings)
	}

	// config get names the live parameter's setting, never a parameter.
	out, err = output46Run(t, o, fns, "config", "get", "workers", "--json")
	if err != nil {
		t.Fatal(err)
	}
	doc, raw := output46JSON(t, out)
	if doc.Setting["key"] != "workers" {
		t.Errorf("get workers --json: setting = %v", doc.Setting)
	}
	if _, ok := raw["parameters"]; ok {
		t.Errorf("get workers --json carries parameters:\n%s", out)
	}
}

// TestConfigParameterOutput46ExcludesUnsupported checks that a flag
// parameter whose Type is not a ParameterTypes type is not reported, and
// that config get does not find it, while the same function's supported
// parameter is reported.
//
// yass: settings@ConfigCommand::RETURN[21]#81e569ae
// yass: settings@ConfigCommand::RETURN[10]#27445afb
// yass: settings@ConfigCommand::ERROR[4]#1ea2f98e
func TestConfigParameterOutput46ExcludesUnsupported(t *testing.T) {
	o := output46Opts(t, NewSettings())
	fns := []any{output46Odd}
	out, err := output46Run(t, o, fns, "config", "list")
	if err != nil {
		t.Fatal(err)
	}
	want := output46Table(
		output46Header,
		[]string{"keep", "k", "default", "MYAPP_KEEP", "odd", ""},
	)
	if got := output46Body(t, out); got != want {
		t.Errorf("config list table:\n%s\nwant:\n%s", got, want)
	}
	out, err = output46Run(t, o, fns, "config", "list", "--json")
	if err != nil {
		t.Fatal(err)
	}
	doc, _ := output46JSON(t, out)
	if len(doc.Parameters) != 1 || doc.Parameters[0]["key"] != "keep" {
		t.Errorf("parameters = %v, want only keep", doc.Parameters)
	}
	for _, key := range []string{"odd", "myapp.odd"} {
		out, err = output46Run(t, o, fns, "config", "get", key)
		if !errors.Is(err, ErrUnknownSetting) || out != "" {
			t.Errorf("get %s: %v, output %q; want ErrUnknownSetting and no output", key, err, out)
		}
	}
}

// TestConfigParameterOutput46ExcludesPositional checks that config get finds
// no positional argument, by name or by the source key it would have, while
// the same function's flags are found.
//
// yass: settings@ConfigCommand::RETURN[17]#b1cd708e
// yass: settings@ConfigCommand::ERROR[4]#1ea2f98e
func TestConfigParameterOutput46ExcludesPositional(t *testing.T) {
	o := output46Opts(t, NewSettings())
	fns := []any{output46Serve}
	for _, key := range []string{"name", "myapp.name"} {
		for _, args := range [][]string{{"config", "get", key}, {"config", "get", key, "--json"}} {
			out, err := output46Run(t, o, fns, args...)
			if !errors.Is(err, ErrUnknownSetting) || out != "" {
				t.Errorf("%v: %v, output %q; want ErrUnknownSetting and no output", args, err, out)
			}
		}
	}
	if _, err := output46Run(t, o, fns, "config", "get", "port"); err != nil {
		t.Errorf("get port: %v", err)
	}
}

// TestConfigParameterOutput46GetMultiple checks config get by a parameter's
// key and by its source key when several functions declare it: one text
// block per function ordered by command and separated by one empty line,
// each with every field on its own line, and a JSON parameters array sorted
// by command in place of setting and settings.
//
// yass: settings@ConfigCommand::INPUT[8]#94b1d57f
// yass: settings@ConfigCommand::RETURN[1]#5657a40f
// yass: settings@ConfigCommand::RETURN[2]#b87354bc
// yass: settings@ConfigCommand::RETURN[14]#0a46ee81
// yass: settings@ConfigCommand::RETURN[19]#6a0e359d
// yass: settings@ConfigCommand::RETURN[20]#46bba64f
func TestConfigParameterOutput46GetMultiple(t *testing.T) {
	reg := NewSettings()
	DefineSetting(reg, "zone", SettingSpec[string]{Default: "eu"})
	o := output46Opts(t, reg)
	fns := []any{output46Serve, output46Alpha, output46Migrate}
	block := func(command, desc, def string) string {
		return "Key          port\n" +
			"Command      " + command + "\n" +
			"Env          MYAPP_PORT\n" +
			"Config key   port\n" +
			"Source key   myapp.port\n" +
			"Type         int\n" +
			"Description  " + desc + "\n" +
			"Default      " + def + "\n" +
			"Value        " + def + "\n" +
			"From         default\n" +
			"Secret       false\n"
	}
	want := block("alpha", "", "1") + "\n" + block("db migrate", "database port", "5432") + "\n" + block("serve", "listen port", "8080")
	for _, key := range []string{"port", "myapp.port"} {
		out, err := output46Run(t, o, fns, "config", "get", key)
		if err != nil {
			t.Fatalf("get %s: %v", key, err)
		}
		if !strings.HasPrefix(out, "Config file: none found\nSearch paths: ") {
			t.Errorf("get %s lost its header:\n%s", key, out)
		}
		if got := output46Body(t, out); got != want {
			t.Errorf("get %s:\n%s\nwant:\n%s", key, got, want)
		}
	}

	wantJSON := []map[string]any{
		output46Param("port", "alpha", "int", "", float64(1), float64(1), "default", false),
		output46Param("port", "db migrate", "int", "database port", float64(5432), float64(5432), "default", false),
		output46Param("port", "serve", "int", "listen port", float64(8080), float64(8080), "default", false),
	}
	for _, key := range []string{"port", "myapp.port"} {
		out, err := output46Run(t, o, fns, "config", "get", key, "--json")
		if err != nil {
			t.Fatalf("get %s --json: %v", key, err)
		}
		if !strings.HasSuffix(out, "\n") || !strings.Contains(out, "\n  \"parameters\"") {
			t.Errorf("get %s --json: not two-space indented with a trailing newline:\n%s", key, out)
		}
		doc, raw := output46JSON(t, out)
		if !reflect.DeepEqual(doc.Parameters, wantJSON) {
			t.Errorf("get %s --json: parameters = %v\nwant %v", key, doc.Parameters, wantJSON)
		}
		for _, field := range []string{"setting", "settings"} {
			if _, ok := raw[field]; ok {
				t.Errorf("get %s --json carries %s:\n%s", key, field, out)
			}
		}
		for _, field := range []string{"config_file", "config_name", "search_paths", "load_error"} {
			if _, ok := raw[field]; !ok {
				t.Errorf("get %s --json lacks the header field %s:\n%s", key, field, out)
			}
		}
	}

	// A KEY one function declares names that one parameter only.
	out, err := output46Run(t, o, fns, "config", "get", "dry-run")
	if err != nil {
		t.Fatal(err)
	}
	if got := output46Body(t, out); strings.Count(got, "Key ") != 1 || !strings.Contains(got, "Command      db migrate\n") {
		t.Errorf("get dry-run:\n%s", got)
	}

	// A KEY that names nothing is still unknown.
	for _, args := range [][]string{{"config", "get", "nope"}, {"config", "get", "nope", "--json"}} {
		out, err := output46Run(t, o, fns, args...)
		if !errors.Is(err, ErrUnknownSetting) || out != "" {
			t.Errorf("%v: %v, output %q; want ErrUnknownSetting and no output", args, err, out)
		}
	}
}

// TestConfigParameterOutput46GetSettingFirst checks that config get names a
// setting, never a plain parameter, when KEY equals a full setting key or a
// setting source key, whether KEY is the parameter's key or its source key.
//
// yass: settings@ConfigCommand::INPUT[6]#0ccab515
// yass: settings@ConfigCommand::INPUT[8]#94b1d57f
// yass: settings@ConfigCommand::RETURN[2]#b87354bc
func TestConfigParameterOutput46GetSettingFirst(t *testing.T) {
	fns := []any{output46Serve}

	// A setting key equals a flag name only when declared after the load,
	// since preparation rejects the collision.
	t.Run("setting key equals parameter key", func(t *testing.T) {
		reg := NewSettings()
		root, _, err := New(output46Opts(t, reg)...).Build(fns...)
		if err != nil {
			t.Fatal(err)
		}
		DefineSetting(reg, "port", SettingSpec[int]{Default: 1})
		out, err := output46Exec(root, "config", "get", "port")
		if err != nil {
			t.Fatal(err)
		}
		if body := output46Body(t, out); !strings.HasPrefix(body, "Key          port\nEnv  ") || strings.Contains(body, "Command") {
			t.Errorf("get port:\n%s\nwant the setting report", body)
		}
		out, err = output46Exec(root, "config", "get", "port", "--json")
		if err != nil {
			t.Fatal(err)
		}
		doc, raw := output46JSON(t, out)
		if _, ok := raw["parameters"]; ok || doc.Setting["key"] != "port" {
			t.Errorf("get port --json: %s", out)
		}
		out, err = output46Exec(root, "config", "list", "--json")
		if err != nil {
			t.Fatal(err)
		}
		doc, _ = output46JSON(t, out)
		found := false
		for _, p := range doc.Parameters {
			if p["key"] == "port" && p["command"] == "serve" {
				found = true
			}
		}
		if len(doc.Parameters) != 7 || !found {
			t.Errorf("list --json: parameters = %v, want all seven parameters including port of serve beside the setting", doc.Parameters)
		}
	})
	cases := []struct {
		name    string
		define  func(*Settings)
		key     string
		setting string
	}{
		{"setting source key equals parameter key", func(r *Settings) {
			DefineSetting(r, "listen", SettingSpec[int]{Default: 2, SourceKey: "port"})
		}, "port", "listen"},
		{"setting key equals parameter source key", func(r *Settings) {
			DefineSetting(r, "myapp.port", SettingSpec[int]{Default: 3})
		}, "myapp.port", "myapp.port"},
		{"setting source key equals parameter source key", func(r *Settings) {
			DefineSetting(r, "listen", SettingSpec[int]{Default: 4, SourceKey: "myapp.port"})
		}, "myapp.port", "listen"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reg := NewSettings()
			tc.define(reg)
			o := output46Opts(t, reg)

			out, err := output46Run(t, o, fns, "config", "get", tc.key)
			if err != nil {
				t.Fatal(err)
			}
			body := output46Body(t, out)
			if !strings.HasPrefix(body, "Key          "+tc.setting+"\nEnv  ") || strings.Contains(body, "Command") || strings.Count(body, "\n") != 10 {
				t.Errorf("get %s:\n%s\nwant the setting %s report", tc.key, body, tc.setting)
			}

			out, err = output46Run(t, o, fns, "config", "get", tc.key, "--json")
			if err != nil {
				t.Fatal(err)
			}
			doc, raw := output46JSON(t, out)
			if doc.Setting["key"] != tc.setting {
				t.Errorf("get %s --json: setting = %v, want %s", tc.key, doc.Setting, tc.setting)
			}
			for _, field := range []string{"parameters", "settings"} {
				if _, ok := raw[field]; ok {
					t.Errorf("get %s --json carries %s:\n%s", tc.key, field, out)
				}
			}

			// The list still reports the parameter beside the setting.
			out, err = output46Run(t, o, fns, "config", "list", "--json")
			if err != nil {
				t.Fatal(err)
			}
			doc, _ = output46JSON(t, out)
			found := false
			for _, p := range doc.Parameters {
				if p["key"] == "port" && p["command"] == "serve" {
					found = true
				}
			}
			if !found {
				t.Errorf("list --json lacks the port parameter of serve: %v", doc.Parameters)
			}
		})
	}
}

// TestConfigParameterOutput46GetKeyBeforeSourceKey checks that a KEY equal
// to a plain parameter's key names that parameter only, not another whose
// source key equals KEY.
//
// yass: settings@ConfigCommand::INPUT[8]#94b1d57f
// yass: settings@ConfigCommand::RETURN[19]#6a0e359d
func TestConfigParameterOutput46GetKeyBeforeSourceKey(t *testing.T) {
	o := output46Opts(t, NewSettings(), WithSourcePrefix("svc"))
	fns := []any{output46Alpha, output46Dotted}
	out, err := output46Run(t, o, fns, "config", "get", "svc.port", "--json")
	if err != nil {
		t.Fatal(err)
	}
	doc, _ := output46JSON(t, out)
	if len(doc.Parameters) != 1 || doc.Parameters[0]["key"] != "svc.port" || doc.Parameters[0]["command"] != "dotted" {
		t.Errorf("get svc.port --json: parameters = %v, want only svc.port of dotted", doc.Parameters)
	}
	if len(doc.Parameters) == 1 && doc.Parameters[0]["source_key"] != "svc.svc.port" {
		t.Errorf("source key = %v, want svc.svc.port", doc.Parameters[0]["source_key"])
	}

	// By its source key alone, svc.port of dotted is found.
	out, err = output46Run(t, o, fns, "config", "get", "svc.svc.port", "--json")
	if err != nil {
		t.Fatal(err)
	}
	doc, _ = output46JSON(t, out)
	if len(doc.Parameters) != 1 || doc.Parameters[0]["command"] != "dotted" {
		t.Errorf("get svc.svc.port --json: parameters = %v, want svc.port of dotted", doc.Parameters)
	}
	out, err = output46Run(t, o, fns, "config", "get", "port")
	if err != nil {
		t.Fatal(err)
	}
	if body := output46Body(t, out); !strings.Contains(body, "Command      alpha\n") || !strings.Contains(body, "Source key   svc.port\n") || strings.Contains(body, "dotted") {
		t.Errorf("get port:\n%s", body)
	}
	if _, err := output46Run(t, o, fns, "config", "get", "myapp.port"); !errors.Is(err, ErrUnknownSetting) {
		t.Errorf("get myapp.port under source prefix svc: %v, want ErrUnknownSetting", err)
	}
}

// TestConfigParameterOutput46CommandFromMetadata checks that a row's command
// is the path the function's metadata carries, even after an extension
// renamed one command and moved another.
//
// yass: settings@ConfigCommand::RETURN[14]#0a46ee81
func TestConfigParameterOutput46CommandFromMetadata(t *testing.T) {
	o := output46Opts(t, NewSettings(), WithCobra(func(root *cobra.Command) error {
		for _, c := range root.Commands() {
			switch c.Name() {
			case "alpha":
				c.Use = "renamed"
			case "db":
				for _, m := range c.Commands() {
					if m.Name() == "migrate" {
						c.RemoveCommand(m)
						root.AddCommand(m)
					}
				}
			}
		}
		return nil
	}))
	fns := []any{output46Alpha, output46Migrate}
	out, err := output46Run(t, o, fns, "config", "list", "--json")
	if err != nil {
		t.Fatal(err)
	}
	doc, _ := output46JSON(t, out)
	var got []string
	for _, p := range doc.Parameters {
		got = append(got, p["key"].(string)+"@"+p["command"].(string))
	}
	want := []string{"dry-run@db migrate", "port@alpha", "port@db migrate"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parameters = %v, want %v", got, want)
	}
	out, err = output46Run(t, o, fns, "config", "get", "port")
	if err != nil {
		t.Fatal(err)
	}
	body := output46Body(t, out)
	if !strings.Contains(body, "Command      alpha\n") || !strings.Contains(body, "Command      db migrate\n") || strings.Contains(body, "renamed") {
		t.Errorf("get port:\n%s", body)
	}
}

// TestConfigParameterOutput46Secret checks that a secret parameter's default
// and value are redacted by SecretRedaction in every report, while a zero or
// empty secret stays visible.
//
// yass: settings@ConfigCommand::RETURN[16]#80071f2c
// yass: settings@ConfigCommand::RETURN[14]#0a46ee81
func TestConfigParameterOutput46Secret(t *testing.T) {
	t.Setenv("MYAPP_TOKEN", "s3cret")
	o := output46Opts(t, NewSettings())
	fns := []any{output46Secret}
	leaks := func(args []string, out string) {
		t.Helper()
		for _, s := range []string{"hunter2", "s3cret"} {
			if strings.Contains(out, s) {
				t.Errorf("%v leaks %q:\n%s", args, s, out)
			}
		}
	}

	args := []string{"config", "list"}
	out, err := output46Run(t, o, fns, args...)
	if err != nil {
		t.Fatal(err)
	}
	leaks(args, out)
	want := output46Table(
		output46Header,
		[]string{"blank", `""`, "default", "MYAPP_BLANK", "secret", ""},
		[]string{"password", "****", "default", "MYAPP_PASSWORD", "secret", ""},
		[]string{"pin", "0", "default", "MYAPP_PIN", "secret", ""},
		[]string{"token", "****", "env", "MYAPP_TOKEN", "secret", ""},
	)
	if got := output46Body(t, out); got != want {
		t.Errorf("config list table:\n%s\nwant:\n%s", got, want)
	}

	args = []string{"config", "list", "--json"}
	out, err = output46Run(t, o, fns, args...)
	if err != nil {
		t.Fatal(err)
	}
	leaks(args, out)
	doc, _ := output46JSON(t, out)
	wantJSON := []map[string]any{
		output46Param("blank", "secret", "string", "", "", "", "default", true),
		output46Param("password", "secret", "string", "", "****", "****", "default", true),
		output46Param("pin", "secret", "int", "", float64(0), float64(0), "default", true),
		output46Param("token", "secret", "string", "", "", "****", "env", true),
	}
	if !reflect.DeepEqual(doc.Parameters, wantJSON) {
		t.Errorf("parameters = %v\nwant %v", doc.Parameters, wantJSON)
	}

	for _, key := range []string{"password", "myapp.password"} {
		args = []string{"config", "get", key}
		out, err = output46Run(t, o, fns, args...)
		if err != nil {
			t.Fatal(err)
		}
		leaks(args, out)
		for _, line := range []string{"Default      ****\n", "Value        ****\n", "Secret       true\n"} {
			if !strings.Contains(out, line) {
				t.Errorf("get %s lacks %q:\n%s", key, line, out)
			}
		}
	}
	args = []string{"config", "get", "token", "--json"}
	out, err = output46Run(t, o, fns, args...)
	if err != nil {
		t.Fatal(err)
	}
	leaks(args, out)
	doc, _ = output46JSON(t, out)
	if len(doc.Parameters) != 1 || !reflect.DeepEqual(doc.Parameters[0], wantJSON[3]) {
		t.Errorf("get token --json: parameters = %v\nwant [%v]", doc.Parameters, wantJSON[3])
	}
}

// TestConfigParameterOutput46TextCells checks that a parameter's value,
// default and description holding a tab, newline, escape or invalid UTF-8
// stay on one row of the table and one line of the get report as quoted
// text cells, and are raw in JSON.
//
// yass: settings@ConfigCommand::RETURN[1]#5657a40f
// yass: settings@ConfigCommand::RETURN[2]#b87354bc
// yass: settings@ConfigCommand::RETURN[3]#2b2f92e9
// yass: settings@ConfigCommand::RETURN[20]#46bba64f
func TestConfigParameterOutput46TextCells(t *testing.T) {
	t.Setenv("MYAPP_NOTE", "a\tb\nc")
	t.Setenv("MYAPP_BAD", "x\xffy")
	o := output46Opts(t, NewSettings())
	fns := []any{output46Cells}

	out, err := output46Run(t, o, fns, "config", "list")
	if err != nil {
		t.Fatal(err)
	}
	want := output46Table(
		output46Header,
		[]string{"bad", `"x\xffy"`, "env", "MYAPP_BAD", "cells", `"bad\xffutf8"`},
		[]string{"note", `"a\tb\nc"`, "env", "MYAPP_NOTE", "cells", `"free\ttext"`},
	)
	if got := output46Body(t, out); got != want {
		t.Errorf("config list table:\n%s\nwant:\n%s", got, want)
	}

	out, err = output46Run(t, o, fns, "config", "get", "note")
	if err != nil {
		t.Fatal(err)
	}
	wantGet := "Key          note\n" +
		"Command      cells\n" +
		"Env          MYAPP_NOTE\n" +
		"Config key   note\n" +
		"Source key   myapp.note\n" +
		"Type         string\n" +
		"Description  \"free\\ttext\"\n" +
		"Default      \"\\x1b[31mred\"\n" +
		"Value        \"a\\tb\\nc\"\n" +
		"From         env\n" +
		"Secret       false\n"
	if got := output46Body(t, out); got != wantGet {
		t.Errorf("get note:\n%s\nwant:\n%s", got, wantGet)
	}

	out, err = output46Run(t, o, fns, "config", "get", "note", "--json")
	if err != nil {
		t.Fatal(err)
	}
	doc, _ := output46JSON(t, out)
	if len(doc.Parameters) != 1 {
		t.Fatalf("get note --json: parameters = %v", doc.Parameters)
	}
	p := doc.Parameters[0]
	if p["value"] != "a\tb\nc" || p["default"] != "\x1b[31mred" || p["description"] != "free\ttext" {
		t.Errorf("get note --json is not raw: %v", p)
	}
}

// TestConfigParameterOutput46CommandCell checks that a command path holding
// a tab or newline is a quoted text cell on one row of the table and one line
// of the get report, and raw in JSON.
//
// yass: settings@ConfigCommand::RETURN[1]#5657a40f
// yass: settings@ConfigCommand::RETURN[2]#b87354bc
// yass: settings@ConfigCommand::RETURN[14]#0a46ee81
// yass: settings@ConfigCommand::RETURN[20]#46bba64f
func TestConfigParameterOutput46CommandCell(t *testing.T) {
	o := output46Opts(t, NewSettings())
	fns := []any{output46CtlCmd}
	cell := `"ctl\tcmd sub\nx"`

	out, err := output46Run(t, o, fns, "config", "list")
	if err != nil {
		t.Fatal(err)
	}
	want := output46Table(
		output46Header,
		[]string{"mode", "on", "default", "MYAPP_MODE", cell, "a mode"},
	)
	if got := output46Body(t, out); got != want {
		t.Errorf("config list table:\n%s\nwant:\n%s", got, want)
	}

	out, err = output46Run(t, o, fns, "config", "get", "mode")
	if err != nil {
		t.Fatal(err)
	}
	wantGet := "Key          mode\n" +
		"Command      " + cell + "\n" +
		"Env          MYAPP_MODE\n" +
		"Config key   mode\n" +
		"Source key   myapp.mode\n" +
		"Type         string\n" +
		"Description  a mode\n" +
		"Default      on\n" +
		"Value        on\n" +
		"From         default\n" +
		"Secret       false\n"
	if got := output46Body(t, out); got != wantGet {
		t.Errorf("get mode:\n%s\nwant:\n%s", got, wantGet)
	}

	out, err = output46Run(t, o, fns, "config", "get", "mode", "--json")
	if err != nil {
		t.Fatal(err)
	}
	doc, _ := output46JSON(t, out)
	if len(doc.Parameters) != 1 || doc.Parameters[0]["command"] != "ctl\tcmd sub\nx" {
		t.Errorf("get mode --json: parameters = %v, want the raw command", doc.Parameters)
	}
}

// output46FailedLoad returns the options of an App whose settings load fails
// on a bad environment value for setting count.
func output46FailedLoad(t *testing.T) (*Settings, []Option) {
	t.Helper()
	reg := NewSettings()
	DefineSetting(reg, "count", SettingSpec[int]{Desc: "a count"})
	t.Setenv("MYAPP_COUNT", "many")
	return reg, output46Opts(t, reg)
}

// TestConfigParameterOutput46CheckSettingsOnly checks that config check
// treats the key or source key of a plain parameter as no setting, in both
// forms and after a failed load, while it still checks settings.
//
// yass: settings@ConfigCommand::ERROR[10]#1546bb4c
// yass: settings@ConfigCommand::ERROR[6]#f2705536
// yass: settings@ConfigCommand::RETURN[11]#f1c727d2
func TestConfigParameterOutput46CheckSettingsOnly(t *testing.T) {
	fns := []any{output46Serve, output46Migrate}
	check := func(t *testing.T, o []Option) {
		t.Helper()
		for _, key := range []string{"port", "myapp.port", "dry-run", "myapp.dry-run"} {
			out, err := output46Run(t, o, fns, "config", "check", key, "5")
			if !errors.Is(err, ErrUnknownSetting) || out != "" {
				t.Errorf("check %s 5: %q, %v; want ErrUnknownSetting and no output", key, out, err)
			}
			out, err = output46Run(t, o, fns, "config", "check", key, "5", "--json")
			var res map[string]any
			if !errors.Is(err, ErrUnknownSetting) || json.Unmarshal([]byte(out), &res) != nil ||
				res["ok"] != false || res["key"] != key || res["error"] != err.Error() || len(res) != 3 {
				t.Errorf("check %s 5 --json: %s, %v", key, out, err)
			}
		}
	}

	t.Run("loaded", func(t *testing.T) {
		reg := NewSettings()
		DefineSetting(reg, "role", SettingSpec[string]{Default: "host", Validate: OneOf("host", "worker")})
		o := output46Opts(t, reg)
		check(t, o)
		if out, err := output46Run(t, o, fns, "config", "check", "role", "worker"); err != nil || out != "role: value accepted\n" {
			t.Errorf("check role worker: %q, %v", out, err)
		}
	})
	t.Run("failed load", func(t *testing.T) {
		reg, o := output46FailedLoad(t)
		if _, _, err := New(o...).Build(fns...); err != nil {
			t.Fatalf("Build: %v", err)
		}
		if reg.Err() == nil {
			t.Fatal("load did not fail")
		}
		check(t, o)
		if out, err := output46Run(t, o, fns, "config", "check", "count", "3"); err != nil || out != "count: value accepted\n" {
			t.Errorf("check count 3 after a failed load: %q, %v", out, err)
		}
	})
}

// TestConfigParameterOutput46AfterFailedLoad checks that, when the settings
// load failed, bare config, list and get still return nil and report the
// plain parameters beside the load error, in text and JSON.
//
// yass: settings@ConfigCommand::RETURN[9]#11d7ebd4
// yass: settings@ConfigCommand::RETURN[10]#27445afb
// yass: settings@ConfigCommand::RETURN[19]#6a0e359d
// yass: settings@ConfigCommand::INVARIANT[2]#cd7c67b8
func TestConfigParameterOutput46AfterFailedLoad(t *testing.T) {
	reg, o := output46FailedLoad(t)
	fns := []any{output46Serve, output46Migrate}
	if _, _, err := New(o...).Build(fns...); err != nil || reg.Err() == nil {
		t.Fatalf("Build: %v; load error %v, want a failed load", err, reg.Err())
	}

	for _, args := range [][]string{{"config"}, {"config", "list"}} {
		out, err := output46Run(t, o, fns, args...)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if !strings.Contains(out, "Load error: venom: setting \"count\" from env") {
			t.Errorf("%v does not report the load error:\n%s", args, out)
		}
		for _, row := range [][]string{
			output46Header,
			{"port", "5432", "default", "MYAPP_PORT", "db migrate", "database port"},
			{"port", "8080", "default", "MYAPP_PORT", "serve", "listen port"},
		} {
			if !output46HasRow(out, row) {
				t.Errorf("%v lacks the row %q:\n%s", args, row, out)
			}
		}
	}

	for _, args := range [][]string{{"config", "--json"}, {"config", "list", "--json"}} {
		out, err := output46Run(t, o, fns, args...)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		doc, _ := output46JSON(t, out)
		if doc.LoadError == nil || !strings.Contains(*doc.LoadError, "many") {
			t.Errorf("%v: load_error = %v", args, doc.LoadError)
		}
		if len(doc.Parameters) != 9 {
			t.Errorf("%v: %d parameter objects, want 9:\n%s", args, len(doc.Parameters), out)
		}
	}

	out, err := output46Run(t, o, fns, "config", "get", "port")
	if err != nil {
		t.Fatalf("get port: %v", err)
	}
	if !strings.Contains(out, "Load error: ") || strings.Count(out, "Command      ") != 2 {
		t.Errorf("get port after a failed load:\n%s", out)
	}
	out, err = output46Run(t, o, fns, "config", "get", "myapp.port", "--json")
	if err != nil {
		t.Fatalf("get myapp.port --json: %v", err)
	}
	doc, _ := output46JSON(t, out)
	if doc.LoadError == nil || len(doc.Parameters) != 2 {
		t.Errorf("get myapp.port --json after a failed load: %s", out)
	}
	out, err = output46Run(t, o, fns, "config", "get", "nope")
	if !errors.Is(err, ErrUnknownSetting) || out != "" {
		t.Errorf("get nope after a failed load: %v, output %q", err, out)
	}
}

// output46HasRow reports whether out holds a table line whose cells, split
// at runs of two or more spaces, are cells.
func output46HasRow(out string, cells []string) bool {
	for _, l := range strings.Split(out, "\n") {
		if reflect.DeepEqual(output46Gap.Split(strings.TrimRight(l, " "), -1), cells) {
			return true
		}
	}
	return false
}

// output46Gap separates the cells of a table line.
var output46Gap = regexp.MustCompile(` {2,}`)
