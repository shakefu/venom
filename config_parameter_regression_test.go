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
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// Regression tests for the built-in config command's report of plain
// parameters: resolution parity with dispatch, a reused Build tree, Lookup
// call sites, redaction and the shape of both output forms.

func cfgParamServe(ctx context.Context, port int, region string, timeout time.Duration, replicas int, count int, retries int) error {
	return nil
}
func cfgParamAdmin(ctx context.Context, port int) error { return nil }
func cfgParamSecret(ctx context.Context, token string, apikey string, pass string) error {
	return nil
}
func cfgParamExcl(ctx context.Context, batch *Setting[int], normal int, weird chan int, dest string) error {
	return nil
}
func cfgParamBound(ctx context.Context, port int, host string, tags []string) error { return nil }

func init() {
	Register(&FuncMeta{
		FullName:    funcName(cfgParamServe),
		CommandPath: []string{"cfg-serve"},
		Params: []ParamMeta{
			{Name: "port", Type: "int", FlagName: "port", Default: "8080", Desc: "listen port"},
			{Name: "region", Type: "string", FlagName: "region", Desc: "region"},
			{Name: "timeout", Type: "time.Duration", FlagName: "timeout", Default: "5s", Desc: "request timeout"},
			{Name: "replicas", Type: "int", FlagName: "replicas", Default: "3", Desc: "replica count"},
			{Name: "count", Type: "int", FlagName: "count", Desc: "how many"},
			{Name: "retries", Type: "int", FlagName: "retries", Desc: "retry count"},
		},
	})
	Register(&FuncMeta{
		FullName:    funcName(cfgParamAdmin),
		CommandPath: []string{"cfg", "admin"},
		Params: []ParamMeta{
			{Name: "port", Type: "int", FlagName: "port", Default: "9090", Desc: "admin port"},
		},
	})
	Register(&FuncMeta{
		FullName:    funcName(cfgParamSecret),
		CommandPath: []string{"cfg-secret"},
		Params: []ParamMeta{
			{Name: "token", Type: "string", FlagName: "token", Desc: "api token", Secret: true},
			{Name: "apikey", Type: "string", FlagName: "apikey", Desc: "api key", Secret: true},
			{Name: "pass", Type: "string", FlagName: "pass", Default: "hunter2", Desc: "password", Secret: true},
		},
	})
	Register(&FuncMeta{
		FullName:    funcName(cfgParamExcl),
		CommandPath: []string{"cfg-excl"},
		Params: []ParamMeta{
			{Name: "batch", Type: "int", FlagName: "batch", Default: "10", Desc: "items per batch", Live: true},
			{Name: "normal", Type: "int", FlagName: "normal", Default: "1", Desc: "normal one"},
			{Name: "weird", Type: "chan int", FlagName: "weird", Desc: "unsupported"},
		},
		PositionalArgs: []PositionalArgMeta{
			{Name: "dest", Type: "string", Position: 0, Cardinality: ArgOptional},
		},
	})
	Register(&FuncMeta{
		FullName:    funcName(cfgParamBound),
		CommandPath: []string{"cfg-bound"},
		Params: []ParamMeta{
			{Name: "port", Type: "int", FlagName: "port", Desc: "listen port"},
			{Name: "host", Type: "string", FlagName: "host", Desc: "host"},
			{Name: "tags", Type: "[]string", FlagName: "tags", Desc: "tags"},
		},
	})
}

// runConfigFns builds the App with fns and dispatches args through the cobra
// root, returning standard output and the error.
func runConfigFns(t *testing.T, o []Option, fns []any, args ...string) (string, error) {
	t.Helper()
	root, _, err := New(o...).Build(fns...)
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

// cfgParamApp builds the options of a small app whose cfg-serve command
// exercises every layer: count from an unusable environment value, region
// from a usable one, port from the source, timeout from the config file,
// retries from a WithViper SetDefault and replicas from its annotation. The
// mode setting interleaves with the parameter rows.
func cfgParamApp(t *testing.T, extra ...Option) (*fakeSource, string, []Option) {
	t.Helper()
	cfgUnsetenv(t, "MYAPP_PORT", "MYAPP_TIMEOUT", "MYAPP_REPLICAS", "MYAPP_RETRIES", "MYAPP_MODE")
	reg := NewSettings()
	DefineSetting(reg, "mode", SettingSpec[string]{Default: "drain", Desc: "service mode"})
	dir := t.TempDir()
	cfgFile := filepath.Join(dir, ".myapp.yaml")
	if err := os.WriteFile(cfgFile, []byte("timeout: 45s\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	src := newFakeSource()
	src.vals["myapp.port"] = "9090"
	t.Setenv("MYAPP_REGION", "eu")
	t.Setenv("MYAPP_COUNT", "abc")
	o := append([]Option{
		WithName("myapp"), WithConfigPaths(dir), WithSettings(reg), WithSource(src),
		WithConfigCommand(""),
		WithViper(func(v *viper.Viper) error {
			v.SetDefault("retries", 2)
			return nil
		}),
	}, extra...)
	return src, cfgFile, o
}

// TestConfigCommandParameterList checks the merged text table: one row per
// setting and per plain parameter sorted by key, the COMMAND column with the
// command path of each parameter and an empty cell for each setting, and the
// value and layer each parameter's command would resolve right now, including
// an environment value only the command itself rejects.
//
// yass: settings@ConfigCommand::RETURN[1]#5657a40f
// yass: settings@ConfigCommand::RETURN[10]#27445afb
// yass: settings@ConfigCommand::RETURN[14]#0a46ee81
// yass: settings@ConfigCommand::RETURN[15]#b21c48b4
// yass: settings@ConfigCommand::RETURN[20]#46bba64f
// yass: settings@ConfigCommand::ERROR[11]#cce2126a
func TestConfigCommandParameterList(t *testing.T) {
	_, cfgFile, o := cfgParamApp(t)
	out, err := runConfigFns(t, o, []any{cfgParamServe}, "config", "list")
	if err != nil {
		t.Fatal(err)
	}
	want := "Config file: " + cfgFile + "\n" +
		"Search paths: " + filepath.Dir(cfgFile) + " (config name .myapp)\n" +
		"\n" +
		"KEY       VALUE  FROM     ENV             COMMAND    DESCRIPTION\n" +
		"count     abc    env      MYAPP_COUNT     cfg-serve  how many\n" +
		"mode      drain  default  MYAPP_MODE                 service mode\n" +
		"port      9090   source   MYAPP_PORT      cfg-serve  listen port\n" +
		"region    eu     env      MYAPP_REGION    cfg-serve  region\n" +
		"replicas  3      default  MYAPP_REPLICAS  cfg-serve  replica count\n" +
		"retries   2      viper    MYAPP_RETRIES   cfg-serve  retry count\n" +
		"timeout   45s    config   MYAPP_TIMEOUT   cfg-serve  request timeout\n"
	if out != want {
		t.Errorf("config list:\n%s\nwant:\n%s", out, want)
	}
}

// TestConfigCommandParameterJSON checks the parameters array of the JSON
// report: one object per plain parameter sorted by key then command, with the
// value formatted by ConfigValueFormat, including a value only the command's
// own strict conversion would reject.
//
// yass: settings@ConfigCommand::RETURN[2]#b87354bc
// yass: settings@ConfigCommand::RETURN[3]#2b2f92e9
// yass: settings@ConfigCommand::RETURN[10]#27445afb
// yass: settings@ConfigCommand::RETURN[14]#0a46ee81
// yass: settings@ConfigCommand::RETURN[15]#b21c48b4
func TestConfigCommandParameterJSON(t *testing.T) {
	_, cfgFile, o := cfgParamApp(t)
	out, err := runConfigFns(t, o, []any{cfgParamServe}, "config", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		ConfigFile string           `json:"config_file"`
		Settings   []map[string]any `json:"settings"`
		Parameters []map[string]any `json:"parameters"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if doc.ConfigFile != cfgFile || len(doc.Settings) != 1 || doc.Settings[0]["key"] != "mode" {
		t.Errorf("header or settings = %+v", doc)
	}
	byKey := map[string]map[string]any{}
	for _, p := range doc.Parameters {
		byKey[p["key"].(string)] = p
	}
	if len(doc.Parameters) != 6 {
		t.Fatalf("%d parameters, want 6: %s", len(doc.Parameters), out)
	}
	port := map[string]any{
		"key": "port", "command": "cfg-serve", "env": "MYAPP_PORT", "config_key": "port",
		"source_key": "myapp.port", "type": "int", "description": "listen port",
		"default": float64(8080), "value": float64(9090), "layer": "source", "secret": false,
	}
	if !reflect.DeepEqual(byKey["port"], port) {
		t.Errorf("port = %v\nwant %v", byKey["port"], port)
	}
	if got := byKey["timeout"]; got["value"] != "45s" || got["default"] != "5s" || got["layer"] != "config" {
		t.Errorf("timeout = %v, want durations as text from the config file", got)
	}
	if got := byKey["count"]; got["value"] != "abc" || got["layer"] != "env" {
		t.Errorf("count = %v, want the raw unusable value at its layer", got)
	}
	if got := byKey["retries"]; got["value"] != float64(2) || got["layer"] != "viper" {
		t.Errorf("retries = %v, want the SetDefault value at the viper layer", got)
	}
	if got := byKey["replicas"]; got["value"] != float64(3) || got["layer"] != "default" {
		t.Errorf("replicas = %v, want the annotation default", got)
	}
}

// TestConfigCommandGetParameter checks config get by a parameter's flag name
// and by its source key, in text and in JSON, where the one parameter KEY
// names is still written as a parameters array, and that a key naming
// neither a setting nor a parameter still fails, for get and for check alike.
//
// yass: settings@ConfigCommand::INPUT[8]#94b1d57f
// yass: settings@ConfigCommand::RETURN[1]#5657a40f
// yass: settings@ConfigCommand::RETURN[2]#b87354bc
// yass: settings@ConfigCommand::RETURN[19]#6a0e359d
// yass: settings@ConfigCommand::ERROR[4]#1ea2f98e
// yass: settings@ConfigCommand::ERROR[10]#1546bb4c
func TestConfigCommandGetParameter(t *testing.T) {
	_, cfgFile, o := cfgParamApp(t)
	want := "Config file: " + cfgFile + "\n" +
		"Search paths: " + filepath.Dir(cfgFile) + " (config name .myapp)\n" +
		"\n" +
		"Key          port\n" +
		"Command      cfg-serve\n" +
		"Env          MYAPP_PORT\n" +
		"Config key   port\n" +
		"Source key   myapp.port\n" +
		"Type         int\n" +
		"Description  listen port\n" +
		"Default      8080\n" +
		"Value        9090\n" +
		"From         source\n" +
		"Secret       false\n"
	for _, key := range []string{"port", "myapp.port"} {
		out, err := runConfigFns(t, o, []any{cfgParamServe}, "config", "get", key)
		if err != nil {
			t.Fatal(err)
		}
		if out != want {
			t.Errorf("get %s:\n%s\nwant:\n%s", key, out, want)
		}
	}

	out, err := runConfigFns(t, o, []any{cfgParamServe}, "config", "get", "port", "--json")
	if err != nil {
		t.Fatal(err)
	}
	doc := cfgDecode(t, out)
	if p := cfgOne(t, doc); p["command"] != "cfg-serve" || p["value"] != float64(9090) || p["layer"] != "source" {
		t.Errorf("get --json parameter = %v", p)
	}
	raw := cfgRawDoc(t, out)
	for _, member := range []string{"setting", "settings", "parameter"} {
		if _, has := raw[member]; has {
			t.Errorf("get --json carries %s:\n%s", member, out)
		}
	}
	if !strings.HasPrefix(strings.TrimSpace(string(raw["parameters"])), "[") {
		t.Errorf("get --json writes parameters as %s, want an array", raw["parameters"])
	}

	// A setting still resolves ahead of any parameter.
	out, err = runConfigFns(t, o, []any{cfgParamServe}, "config", "get", "mode")
	if err != nil || !strings.Contains(out, "Key          mode") || strings.Contains(out, "\nCommand") {
		t.Errorf("get mode:\n%s\n%v", out, err)
	}

	out, err = runConfigFns(t, o, []any{cfgParamServe}, "config", "get", "nope")
	if !errors.Is(err, ErrUnknownSetting) || out != "" {
		t.Errorf("get nope: %v, output %q; want ErrUnknownSetting", err, out)
	}
	out, err = runConfigFns(t, o, []any{cfgParamServe}, "config", "check", "port", "9090")
	if !errors.Is(err, ErrUnknownSetting) || out != "" {
		t.Errorf("check port: %v, output %q; want ErrUnknownSetting, check reports settings only", err, out)
	}
}

// TestConfigCommandParameterSharedFlag checks that two commands declaring one
// flag name give one row each, sorted by command, and that get, by the flag
// name and by the source key, reports both of them in that order, each with
// its own default, and drops neither.
//
// yass: settings@ConfigCommand::INPUT[8]#94b1d57f
// yass: settings@ConfigCommand::RETURN[10]#27445afb
// yass: settings@ConfigCommand::RETURN[19]#6a0e359d
func TestConfigCommandParameterSharedFlag(t *testing.T) {
	cfgUnsetenv(t, "MYAPP_PORT", "MYAPP_REGION", "MYAPP_TIMEOUT", "MYAPP_REPLICAS", "MYAPP_COUNT", "MYAPP_RETRIES")
	o := []Option{WithName("myapp"), WithConfigPaths(t.TempDir()), WithSettings(NewSettings()), WithConfigCommand("")}
	out, err := runConfigFns(t, o, []any{cfgParamServe, cfgParamAdmin}, "config", "list", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Parameters []map[string]any `json:"parameters"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var commands []string
	var defaults []any
	for _, p := range doc.Parameters {
		if p["key"] == "port" {
			commands = append(commands, p["command"].(string))
			defaults = append(defaults, p["default"])
		}
	}
	if !reflect.DeepEqual(commands, []string{"cfg admin", "cfg-serve"}) {
		t.Errorf("port rows by command = %v, want the multi-word path first", commands)
	}
	if !reflect.DeepEqual(defaults, []any{float64(9090), float64(8080)}) {
		t.Errorf("port defaults = %v, want each command's own", defaults)
	}

	for _, key := range []string{"port", "myapp.port"} {
		out, err = runConfigFns(t, o, []any{cfgParamServe, cfgParamAdmin}, "config", "get", key)
		if err != nil {
			t.Fatal(err)
		}
		blocks := cfgBlocks(t, out)
		if len(blocks) != 2 {
			t.Fatalf("get %s wrote %d blocks, want one for each command:\n%s", key, len(blocks), out)
		}
		for i, want := range []struct{ command, def string }{{"cfg admin", "9090"}, {"cfg-serve", "8080"}} {
			for label, text := range map[string]string{"Key": "port", "Command": want.command, "Default": want.def, "Value": want.def, "From": "default"} {
				if got, ok := cfgField(blocks[i], label); !ok || got != text {
					t.Errorf("get %s block %d: %s = %q (present %v), want %q:\n%s", key, i, label, got, ok, text, out)
				}
			}
		}

		out, err = runConfigFns(t, o, []any{cfgParamServe, cfgParamAdmin}, "config", "get", key, "--json")
		if err != nil {
			t.Fatal(err)
		}
		got := cfgDecode(t, out).Parameters
		if len(got) != 2 || got[0]["command"] != "cfg admin" || got[0]["default"] != float64(9090) ||
			got[1]["command"] != "cfg-serve" || got[1]["default"] != float64(8080) {
			t.Errorf("get %s --json parameters = %v, want both commands in order", key, got)
		}
	}
}

// TestConfigCommandParameterSecret checks that a @secret parameter's value
// and default are redacted in both forms, while an unset one stays visible.
//
// yass: settings@ConfigCommand::RETURN[10]#27445afb
// yass: settings@ConfigCommand::RETURN[16]#80071f2c
func TestConfigCommandParameterSecret(t *testing.T) {
	cfgUnsetenv(t, "MYAPP_TOKEN", "MYAPP_APIKEY", "MYAPP_PASS")
	src := newFakeSource()
	src.vals["myapp.token"] = "s3cr3t"
	o := []Option{WithName("myapp"), WithConfigPaths(t.TempDir()), WithSettings(NewSettings()), WithSource(src), WithConfigCommand("")}

	out, err := runConfigFns(t, o, []any{cfgParamSecret}, "config", "list")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "s3cr3t") || strings.Contains(out, "hunter2") {
		t.Errorf("secret value leaked:\n%s", out)
	}
	for _, line := range []string{
		"apikey  \"\"     default",
		"pass    ****   default",
		"token   ****   source",
	} {
		if !strings.Contains(out, line) {
			t.Errorf("list lacks %q:\n%s", line, out)
		}
	}

	out, err = runConfigFns(t, o, []any{cfgParamSecret}, "config", "list", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Parameters []map[string]any `json:"parameters"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	byKey := map[string]map[string]any{}
	for _, p := range doc.Parameters {
		byKey[p["key"].(string)] = p
	}
	if p := byKey["token"]; p["value"] != "****" || p["default"] != "" || p["secret"] != true || p["layer"] != "source" {
		t.Errorf("token = %v", p)
	}
	if p := byKey["pass"]; p["value"] != "****" || p["default"] != "****" {
		t.Errorf("pass = %v, want the nonempty default redacted too", p)
	}
	if p := byKey["apikey"]; p["value"] != "" || p["default"] != "" || p["secret"] != true {
		t.Errorf("apikey = %v, want an unset secret visible", p)
	}
	if strings.Contains(out, "s3cr3t") || strings.Contains(out, "hunter2") {
		t.Errorf("JSON leaked a secret:\n%s", out)
	}

	out, err = runConfigFns(t, o, []any{cfgParamSecret}, "config", "get", "token")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Value        ****") || !strings.Contains(out, "Secret       true") || strings.Contains(out, "s3cr3t") {
		t.Errorf("get token:\n%s", out)
	}
}

// TestConfigCommandParameterExclusions checks that a positional argument, a
// live parameter and a flag parameter of an unsupported type get no parameter
// row: the live parameter is reported as the setting it is, without a command
// label.
//
// yass: settings@ConfigCommand::RETURN[10]#27445afb
// yass: settings@ConfigCommand::RETURN[17]#b1cd708e
// yass: settings@ConfigCommand::RETURN[18]#23875494
// yass: settings@ConfigCommand::RETURN[21]#81e569ae
func TestConfigCommandParameterExclusions(t *testing.T) {
	cfgUnsetenv(t, "MYAPP_BATCH", "MYAPP_NORMAL")
	o := []Option{WithName("myapp"), WithConfigPaths(t.TempDir()), WithSettings(NewSettings()), WithConfigCommand("")}
	out, err := runConfigFns(t, o, []any{cfgParamExcl}, "config", "list", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Settings   []map[string]any `json:"settings"`
		Parameters []map[string]any `json:"parameters"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(doc.Parameters) != 1 || doc.Parameters[0]["key"] != "normal" || doc.Parameters[0]["command"] != "cfg-excl" {
		t.Errorf("parameters = %v, want only the normal flag", doc.Parameters)
	}
	if len(doc.Settings) != 1 || doc.Settings[0]["key"] != "batch" || doc.Settings[0]["value"] != float64(10) {
		t.Errorf("settings = %v, want the live parameter as its setting", doc.Settings)
	}

	out, err = runConfigFns(t, o, []any{cfgParamExcl}, "config", "list")
	if err != nil {
		t.Fatal(err)
	}
	// Only the table is searched: the header lines hold t.TempDir paths.
	wantRows := []string{
		"KEY     VALUE  FROM     ENV           COMMAND   DESCRIPTION",
		"batch   10     default  MYAPP_BATCH             items per batch",
		"normal  1      default  MYAPP_NORMAL  cfg-excl  normal one",
	}
	rows := cfgTableRows(t, out)
	if !reflect.DeepEqual(rows, wantRows) {
		t.Errorf("list table:\n%s\nwant the live parameter's setting row with an empty COMMAND cell and the one plain parameter:\n%s",
			strings.Join(rows, "\n"), strings.Join(wantRows, "\n"))
	}
	if table := strings.Join(rows, "\n"); strings.Contains(table, "weird") || strings.Contains(table, "dest") || strings.Contains(table, "chan int") {
		t.Errorf("an excluded parameter is listed:\n%s", out)
	}
	for _, key := range []string{"weird", "myapp.weird", "dest", "myapp.dest"} {
		if out, err := runConfigFns(t, o, []any{cfgParamExcl}, "config", "get", key); !errors.Is(err, ErrUnknownSetting) || out != "" {
			t.Errorf("get %s: %v, output %q; want ErrUnknownSetting for an excluded parameter", key, err, out)
		}
	}
}

// TestConfigCommandParameterBoundEnv checks a parameter whose value comes
// from an environment name only the command's own dispatch binds: a prefix
// whose case differs from its upper-cased form. The listing reports the value
// the command would read, as viper's string-slice getter would read it.
//
// yass: settings@ConfigCommand::RETURN[14]#0a46ee81
// yass: settings@ConfigCommand::RETURN[15]#b21c48b4
func TestConfigCommandParameterBoundEnv(t *testing.T) {
	// The AutomaticEnv names stay unset, so only the bound names supply values.
	cfgUnsetenv(t, "MYAPP_PORT", "MYAPP_HOST", "MYAPP_TAGS")
	t.Setenv("myapp_PORT", "7000")
	t.Setenv("myapp_HOST", "example.com")
	t.Setenv("myapp_TAGS", "a b")
	o := []Option{WithName("myapp"), WithEnvPrefix("myapp"), WithConfigPaths(t.TempDir()), WithSettings(NewSettings()), WithConfigCommand("")}
	out, err := runConfigFns(t, o, []any{cfgParamBound}, "config", "list", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Parameters []map[string]any `json:"parameters"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	byKey := map[string]map[string]any{}
	for _, p := range doc.Parameters {
		byKey[p["key"].(string)] = p
	}
	if p := byKey["port"]; p["value"] != float64(7000) || p["layer"] != "env" {
		t.Errorf("port = %v, want the bound-name environment value", p)
	}
	if p := byKey["host"]; p["value"] != "example.com" || p["layer"] != "env" {
		t.Errorf("host = %v", p)
	}
	if p := byKey["tags"]; !reflect.DeepEqual(p["value"], []any{"a", "b"}) || p["layer"] != "env" {
		t.Errorf("tags = %v, want the environment string split as the command reads it", p)
	}
	if p := byKey["port"]; p["env"] != "myapp_PORT" {
		t.Errorf("port env = %v, want the name the flags' derivation gives", p["env"])
	}
}

// cfgTypesArgs is what the cfg-types command received.
type cfgTypesArgs struct {
	verbose bool
	level   int
	size    int64
	ratio   float64
	name    string
	wait    time.Duration
	labels  []string
}

// cfgGot records what the dispatch-parity test commands received.
var cfgGot struct {
	ran    string
	port   int
	token  string
	public string
	types  cfgTypesArgs
}

func cfgRunServe(ctx context.Context, port int) error {
	cfgGot.ran, cfgGot.port = "serve", port
	return nil
}

func cfgRunSecret(ctx context.Context, token string) error {
	cfgGot.ran, cfgGot.token = "z-secret", token
	return nil
}

func cfgRunPublic(ctx context.Context, token string) error {
	cfgGot.ran, cfgGot.public = "a-public", token
	return nil
}

func cfgRunTypes(ctx context.Context, verbose bool, level int, size int64, ratio float64, name string, wait time.Duration, labels []string) error {
	cfgGot.ran = "cfg-types"
	cfgGot.types = cfgTypesArgs{verbose, level, size, ratio, name, wait, labels}
	return nil
}

func cfgRunNested(ctx context.Context, text string, count int) error  { return nil }
func cfgRunPin(ctx context.Context, pin int, ttl time.Duration) error { return nil }
func cfgRunCtl(ctx context.Context, note string) error                { return nil }

func cfgRunHyphen(ctx context.Context, maxConns int) error {
	cfgGot.ran, cfgGot.port = "cfg-hyphen", maxConns
	return nil
}

func init() {
	Register(&FuncMeta{
		FullName:    funcName(cfgRunServe),
		CommandPath: []string{"serve"},
		Params:      []ParamMeta{{Name: "port", Type: "int", FlagName: "port", Default: "8080", Desc: "listen port"}},
	})
	Register(&FuncMeta{
		FullName:    funcName(cfgRunSecret),
		CommandPath: []string{"z-secret"},
		Params:      []ParamMeta{{Name: "token", Type: "string", FlagName: "token", Desc: "api token", Secret: true}},
	})
	Register(&FuncMeta{
		FullName:    funcName(cfgRunPublic),
		CommandPath: []string{"a-public"},
		Params:      []ParamMeta{{Name: "token", Type: "string", FlagName: "token", Desc: "public token"}},
	})
	Register(&FuncMeta{
		FullName:    funcName(cfgRunTypes),
		CommandPath: []string{"cfg-types"},
		Params: []ParamMeta{
			{Name: "verbose", Type: "bool", FlagName: "verbose", Default: "true", Desc: "talk more"},
			{Name: "level", Type: "int", FlagName: "level", Default: "2", Desc: "level"},
			{Name: "size", Type: "int64", FlagName: "size", Default: "1024", Desc: "size"},
			{Name: "ratio", Type: "float64", FlagName: "ratio", Default: "1.5", Desc: "ratio"},
			{Name: "name", Type: "string", FlagName: "name", Default: "anon", Desc: "name"},
			{Name: "wait", Type: "time.Duration", FlagName: "wait", Default: "5s", Desc: "wait"},
			{Name: "labels", Type: "[]string", FlagName: "labels", Default: "x,y", Desc: "labels"},
		},
	})
	Register(&FuncMeta{
		FullName:    funcName(cfgRunNested),
		CommandPath: []string{"cfg-nested"},
		Params: []ParamMeta{
			{Name: "text", Type: "string", FlagName: "text", Desc: "text"},
			{Name: "count", Type: "int", FlagName: "count", Default: "1", Desc: "count"},
		},
	})
	Register(&FuncMeta{
		FullName:    funcName(cfgRunPin),
		CommandPath: []string{"cfg-pin"},
		Params: []ParamMeta{
			{Name: "pin", Type: "int", FlagName: "pin", Desc: "pin", Secret: true},
			{Name: "ttl", Type: "time.Duration", FlagName: "ttl", Default: "30s", Desc: "ttl", Secret: true},
		},
	})
	Register(&FuncMeta{
		FullName:    funcName(cfgRunHyphen),
		CommandPath: []string{"cfg-hyphen"},
		Params:      []ParamMeta{{Name: "maxConns", Type: "int", FlagName: "max-conns", Default: "10", Desc: "connection limit"}},
	})
	Register(&FuncMeta{
		FullName:    funcName(cfgRunCtl),
		CommandPath: []string{"cfg\tctl"},
		Params:      []ParamMeta{{Name: "note", Type: "string", FlagName: "note", Desc: "free\ttext\nhere"}},
	})
}

// cfgDispatch dispatches args on an already built root and returns standard
// output and the error. The caller reuses the root across calls on purpose.
// Cobra keeps a parsed flag's value on a reused command, so the config
// command's own --json flags are cleared first: each call then chooses its
// form by its arguments alone.
func cfgDispatch(root *cobra.Command, args ...string) (string, error) {
	if cc := ConfigCommand(root); cc != nil {
		for _, c := range append([]*cobra.Command{cc}, cc.Commands()...) {
			if f := c.Flags().Lookup("json"); f != nil {
				_ = f.Value.Set("false")
				f.Changed = false
			}
		}
	}
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(io.Discard)
	root.SetArgs(args)
	err := root.Execute()
	return out.String(), err
}

// cfgBuild builds a root over fns, failing the test on a preparation error.
func cfgBuild(t *testing.T, o []Option, fns ...any) (*cobra.Command, *viper.Viper) {
	t.Helper()
	root, v, err := New(o...).Build(fns...)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return root, v
}

// cfgBaseOpts returns the options of an app named myapp with the config
// command, its own empty registry and an empty config directory.
func cfgBaseOpts(t *testing.T, extra ...Option) []Option {
	t.Helper()
	return append([]Option{
		WithName("myapp"), WithConfigPaths(t.TempDir()), WithSettings(NewSettings()), WithConfigCommand(""),
	}, extra...)
}

// cfgConfigDir writes body as .myapp.yaml into a new directory and returns
// the option that points the App at it.
func cfgConfigDir(t *testing.T, body string) Option {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".myapp.yaml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return WithConfigPaths(dir)
}

// cfgUnsetenv removes name from the environment for the test.
func cfgUnsetenv(t *testing.T, names ...string) {
	t.Helper()
	for _, name := range names {
		t.Setenv(name, "") // registers the restore
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
}

// cfgDoc is the decoded JSON report of list or get. Both write plain
// parameters as the parameters array: get holds in it every parameter KEY
// names, one for each command that declares it.
type cfgDoc struct {
	LoadError  *string          `json:"load_error"`
	Settings   []map[string]any `json:"settings"`
	Parameters []map[string]any `json:"parameters"`
	Setting    map[string]any   `json:"setting"`
}

func cfgDecode(t *testing.T, out string) cfgDoc {
	t.Helper()
	var doc cfgDoc
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return doc
}

// cfgOne returns the one parameter object of a get report whose KEY a single
// command declares, failing the test when the report holds any other number.
func cfgOne(t *testing.T, doc cfgDoc) map[string]any {
	t.Helper()
	if len(doc.Parameters) != 1 {
		t.Fatalf("the report holds %d parameter objects, want one: %v", len(doc.Parameters), doc.Parameters)
	}
	return doc.Parameters[0]
}

// cfgBody returns a text report beneath its header: the header lines hold
// t.TempDir paths, whose random digits and whatever TMPDIR is named must not
// be searched for a value the report is to keep out.
func cfgBody(t *testing.T, out string) string {
	t.Helper()
	_, body, ok := strings.Cut(out, "\n\n")
	if !ok {
		t.Fatalf("no empty line after the header:\n%s", out)
	}
	return body
}

// cfgBlocks returns the blocks of a text get report for plain parameters, one
// for each parameter KEY names, in the order written.
func cfgBlocks(t *testing.T, out string) []string {
	t.Helper()
	return strings.Split(strings.TrimSuffix(cfgBody(t, out), "\n"), "\n\n")
}

// cfgParams returns the text of the parameters member of a JSON report, the
// only part of it a test may search for a parameter's value: config_file and
// search_paths hold t.TempDir paths.
func cfgParams(t *testing.T, out string) string {
	t.Helper()
	return string(cfgRawDoc(t, out)["parameters"])
}

// cfgReport returns the part of the report args produced that a test may
// search for a parameter's value: the parameters member of a JSON report, the
// text beneath the header of any other.
func cfgReport(t *testing.T, args []string, out string) string {
	t.Helper()
	if args[len(args)-1] == "--json" {
		return cfgParams(t, out)
	}
	return cfgBody(t, out)
}

// cfgRow returns the parameter object for key and command in a list or get
// report.
func cfgRow(t *testing.T, doc cfgDoc, key, command string) map[string]any {
	t.Helper()
	for _, p := range doc.Parameters {
		if p["key"] == key && p["command"] == command {
			return p
		}
	}
	t.Fatalf("no parameter row %s of %q in %v", key, command, doc.Parameters)
	return nil
}

// cfgJSON dispatches args on root and decodes the JSON report.
func cfgJSON(t *testing.T, root *cobra.Command, args ...string) (cfgDoc, string) {
	t.Helper()
	out, err := cfgDispatch(root, args...)
	if err != nil {
		t.Fatalf("%v: %v", args, err)
	}
	return cfgDecode(t, out), out
}

// cfgTableRows returns the table lines of a text list report, header row
// first, beneath the header.
func cfgTableRows(t *testing.T, out string) []string {
	t.Helper()
	return strings.Split(strings.TrimSuffix(cfgBody(t, out), "\n"), "\n")
}

// cfgField returns the value text of one label line of a get report, with
// the padding after the label removed, and whether the label is present.
func cfgField(out, label string) (string, bool) {
	for _, line := range strings.Split(out, "\n") {
		if rest, ok := strings.CutPrefix(line, label+"  "); ok {
			return strings.TrimLeft(rest, " "), true
		}
		if strings.TrimRight(line, " ") == label {
			return "", true
		}
	}
	return "", false
}

// TestConfigCommandReusedTreeSecretFlag checks that a secret flag given to
// one command of a reused Build tree reaches no later config report: not the
// row of the command that took it, and not the row of another command that
// shares the flag name without @secret, which no redaction would cover.
// config get reports both commands' rows, so both are checked there too.
//
// yass: settings@ConfigCommand::RETURN[25]#efe9966f
// yass: settings@ConfigCommand::RETURN[16]#80071f2c
// yass: settings@ConfigCommand::RETURN[19]#6a0e359d
func TestConfigCommandReusedTreeSecretFlag(t *testing.T) {
	cfgUnsetenv(t, "MYAPP_TOKEN")
	root, v := cfgBuild(t, cfgBaseOpts(t), cfgRunSecret, cfgRunPublic)

	cfgGot.token, cfgGot.public = "", "unset"
	if _, err := cfgDispatch(root, "z-secret", "--token", "s3cr3t"); err != nil || cfgGot.token != "s3cr3t" {
		t.Fatalf("z-secret --token: err %v, token %q; the command must receive its flag", err, cfgGot.token)
	}

	outs := map[string]string{}
	for _, args := range [][]string{
		{"config"}, {"config", "list"}, {"config", "list", "--json"},
		{"config", "get", "token"}, {"config", "get", "myapp.token"},
		{"config", "get", "token", "--json"}, {"config", "get", "myapp.token", "--json"},
	} {
		out, err := cfgDispatch(root, args...)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if strings.Contains(out, "s3cr3t") {
			t.Errorf("%v leaks the flag given to an earlier command:\n%s", args, out)
		}
		// The layer and the redaction marker are searched for beneath the
		// header only, or in the parameters member: the header holds
		// t.TempDir paths. The marker would show that a value reached the
		// secret command's row.
		report := cfgReport(t, args, out)
		if strings.Contains(report, "flag") {
			t.Errorf("%v reports a flag layer:\n%s", args, out)
		}
		if strings.Contains(report, redactionMarker) {
			t.Errorf("%v shows a redacted value where none is set:\n%s", args, out)
		}
		outs[strings.Join(args, " ")] = out
	}

	wantRows := []string{
		`KEY    VALUE  FROM     ENV          COMMAND   DESCRIPTION`,
		`token  ""     default  MYAPP_TOKEN  a-public  public token`,
		`token  ""     default  MYAPP_TOKEN  z-secret  api token`,
	}
	for _, cmd := range []string{"config", "config list"} {
		if rows := cfgTableRows(t, outs[cmd]); !reflect.DeepEqual(rows, wantRows) {
			t.Errorf("%s table:\n%s\nwant:\n%s", cmd, strings.Join(rows, "\n"), strings.Join(wantRows, "\n"))
		}
	}
	doc := cfgDecode(t, outs["config list --json"])
	if len(doc.Parameters) != 2 {
		t.Fatalf("%d parameters, want 2", len(doc.Parameters))
	}
	for i, command := range []string{"a-public", "z-secret"} {
		p := doc.Parameters[i]
		if p["command"] != command || p["value"] != "" || p["default"] != "" || p["layer"] != "default" || p["secret"] != (command == "z-secret") {
			t.Errorf("row %d = %v, want the unset default of %s", i, p, command)
		}
	}
	// get reports the row of each command that declares token: the one that
	// shares the name without @secret, and the one that took the flag.
	for _, cmd := range []string{"config get token", "config get myapp.token"} {
		out := outs[cmd]
		blocks := cfgBlocks(t, out)
		if len(blocks) != 2 {
			t.Fatalf("%s wrote %d blocks, want one for each command:\n%s", cmd, len(blocks), out)
		}
		for i, command := range []string{"a-public", "z-secret"} {
			want := map[string]string{"Command": command, "Default": `""`, "Value": `""`, "From": "default", "Secret": strconv.FormatBool(command == "z-secret")}
			for label, text := range want {
				if got, ok := cfgField(blocks[i], label); !ok || got != text {
					t.Errorf("%s block %d: %s = %q (present %v), want %q:\n%s", cmd, i, label, got, ok, text, out)
				}
			}
		}
		got := cfgDecode(t, outs[cmd+" --json"]).Parameters
		if len(got) != 2 {
			t.Fatalf("%s --json holds %d parameter objects, want 2: %v", cmd, len(got), got)
		}
		for i, command := range []string{"a-public", "z-secret"} {
			if p := got[i]; p["command"] != command || p["value"] != "" || p["default"] != "" || p["layer"] != "default" || p["secret"] != (command == "z-secret") {
				t.Errorf("%s --json parameters[%d] = %v, want the unset default of %s", cmd, i, p, command)
			}
		}
	}

	// The App's viper instance, which Build handed to the embedder, no longer
	// holds the earlier command's flag either.
	if v.IsSet("token") || strings.Contains(fmt.Sprint(v.AllSettings()), "s3cr3t") || v.GetString("token") != "" {
		t.Errorf("viper still holds the earlier flag: IsSet %v, settings %v", v.IsSet("token"), v.AllSettings())
	}

	// The other command, dispatched without its flag, resolves its own unset
	// value, not the first command's flag.
	if _, err := cfgDispatch(root, "a-public"); err != nil || cfgGot.ran != "a-public" || cfgGot.public != "" {
		t.Errorf("a-public: err %v, ran %q, token %q; want the empty default", err, cfgGot.ran, cfgGot.public)
	}

	// The secret command's own row shows the unset value, never the marker
	// of a flag value the report must not know.
	root, _ = cfgBuild(t, cfgBaseOpts(t), cfgRunSecret)
	if _, err := cfgDispatch(root, "z-secret", "--token", "s3cr3t"); err != nil {
		t.Fatal(err)
	}
	doc, out := cfgJSON(t, root, "config", "get", "token", "--json")
	if p := cfgOne(t, doc); p["value"] != "" || p["layer"] != "default" || p["secret"] != true || strings.Contains(out, "s3cr3t") {
		t.Errorf("get token after its own command took the flag = %s", out)
	}
}

// TestConfigCommandReusedTreeFlag checks that a flag given to a command on a
// Build tree is reported by no later config dispatch on that tree: the report
// shows the layer beneath the flag.
//
// yass: settings@ConfigCommand::RETURN[25]#efe9966f
// yass: settings@ConfigCommand::RETURN[15]#b21c48b4
func TestConfigCommandReusedTreeFlag(t *testing.T) {
	cfgUnsetenv(t, "MYAPP_PORT")
	src := newFakeSource()
	src.vals["myapp.port"] = json.Number("5000")
	for _, tc := range []struct {
		name  string
		env   string
		opts  []Option
		value float64
		text  string
		layer string
	}{
		{"default", "", nil, 8080, "8080", "default"},
		{"env", "7000", nil, 7000, "7000", "env"},
		{"config file", "", []Option{cfgConfigDir(t, "port: 3000\n")}, 3000, "3000", "config"},
		{"source", "", []Option{WithSource(src)}, 5000, "5000", "source"},
		{"viper default", "", []Option{WithViper(func(v *viper.Viper) error {
			v.SetDefault("port", 6000)
			return nil
		})}, 6000, "6000", "viper"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.env != "" {
				t.Setenv("MYAPP_PORT", tc.env)
			}
			root, _ := cfgBuild(t, cfgBaseOpts(t, tc.opts...), cfgRunServe)
			cfgGot.port = 0
			if _, err := cfgDispatch(root, "serve", "--port", "4444"); err != nil || cfgGot.port != 4444 {
				t.Fatalf("serve --port 4444: err %v, port %d", err, cfgGot.port)
			}
			for _, args := range [][]string{{"config"}, {"config", "list"}, {"config", "get", "port"}} {
				out, err := cfgDispatch(root, args...)
				if err != nil {
					t.Fatalf("%v: %v", args, err)
				}
				// The header lines hold t.TempDir paths, whose random
				// digits may spell 4444: only the report beneath them is
				// searched.
				if body := cfgBody(t, out); strings.Contains(body, "4444") || strings.Contains(body, "flag") {
					t.Errorf("%v reports the earlier flag:\n%s", args, out)
				}
			}
			out, _ := cfgDispatch(root, "config", "list")
			rows := cfgTableRows(t, out)
			if len(rows) != 2 || !reflect.DeepEqual(strings.Fields(rows[1]), []string{"port", tc.text, tc.layer, "MYAPP_PORT", "serve", "listen", "port"}) {
				t.Errorf("list rows = %q, want port %s from %s", rows, tc.text, tc.layer)
			}
			out, _ = cfgDispatch(root, "config", "get", "port")
			if got, _ := cfgField(out, "Value"); got != tc.text {
				t.Errorf("get port Value = %q, want %s:\n%s", got, tc.text, out)
			}
			if got, _ := cfgField(out, "From"); got != tc.layer {
				t.Errorf("get port From = %q, want %s:\n%s", got, tc.layer, out)
			}
			for _, args := range [][]string{{"config", "list", "--json"}, {"config", "get", "port", "--json"}} {
				doc, out := cfgJSON(t, root, args...)
				p := cfgOne(t, doc)
				// config_file and search_paths hold t.TempDir paths, so
				// only the parameters member is searched for the flag.
				if p["value"] != tc.value || p["layer"] != tc.layer || strings.Contains(cfgParams(t, out), "4444") {
					t.Errorf("%v: port = %v, want %v from %s:\n%s", args, p, tc.value, tc.layer, out)
				}
			}
		})
	}
}

// TestConfigCommandViperKeysUnchanged checks that reporting plain parameters
// leaves the App's viper instance as preparation left it: the same keys and
// the same settings, nested config-file keys included.
//
// yass: settings@ConfigCommand::SIDE-EFFECT[3]#d7b94bd8
func TestConfigCommandViperKeysUnchanged(t *testing.T) {
	cfgUnsetenv(t, "MYAPP_TEXT", "MYAPP_COUNT")
	root, v := cfgBuild(t, cfgBaseOpts(t, cfgConfigDir(t, "text:\n  code: eu\ncount: 30\n")), cfgRunNested)
	snapshot := func() ([]string, map[string]any) {
		keys := v.AllKeys()
		sort.Strings(keys)
		return keys, v.AllSettings()
	}
	keysBefore, settingsBefore := snapshot()
	if !reflect.DeepEqual(keysBefore, []string{"count", "text.code"}) {
		t.Fatalf("keys before = %v, want the two config-file keys", keysBefore)
	}
	wantSettings := map[string]any{"count": 30, "text": map[string]any{"code": "eu"}}
	if !reflect.DeepEqual(settingsBefore, wantSettings) {
		t.Fatalf("settings before = %#v, want %#v", settingsBefore, wantSettings)
	}
	for _, args := range [][]string{
		{"config", "get", "text"}, {"config", "get", "count"}, {"config", "get", "myapp.count"},
		{"config"}, {"config", "list"}, {"config", "list", "--json"}, {"config", "get", "count", "--json"},
	} {
		out, err := cfgDispatch(root, args...)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		// Beneath the header only, or in the parameters member: the header's
		// t.TempDir paths may hold the digits 30.
		if report := cfgReport(t, args, out); args[len(args)-1] != "text" && !strings.Contains(report, "30") {
			t.Errorf("%v did not read the config file's count:\n%s", args, out)
		}
		keys, settings := snapshot()
		if !reflect.DeepEqual(keys, keysBefore) {
			t.Errorf("%v changed viper's keys: %v -> %v", args, keysBefore, keys)
		}
		if !reflect.DeepEqual(settings, settingsBefore) {
			t.Errorf("%v changed viper's settings: %#v -> %#v", args, settingsBefore, settings)
		}
	}
	if _, err := cfgDispatch(root, "config", "get", "text.code"); !errors.Is(err, ErrUnknownSetting) {
		t.Errorf("get text.code: %v, want ErrUnknownSetting", err)
	}
	if keys, settings := snapshot(); !reflect.DeepEqual(keys, keysBefore) || !reflect.DeepEqual(settings, settingsBefore) {
		t.Errorf("an unknown key changed viper: %v, %#v", keys, settings)
	}
}

// TestConfigCommandParameterLayerPrecedence walks the five resolution steps
// of ConfigParameterResolution, with the layers beneath the winning one also
// set, under the default upper-case prefix and under a lower-case or
// mixed-case WithEnvPrefix: an AutomaticEnv or a bound variable over each of
// the config file, a SetDefault and a Set. For every row the command,
// dispatched on the same root, must receive the value the report shows, and
// Lookup must be called only when no environment variable and no viper value
// resolves the parameter.
//
// yass: settings@ConfigCommand::RETURN[14]#0a46ee81
// yass: settings@ConfigCommand::RETURN[15]#b21c48b4
// yass: settings@ConfigCommand::SIDE-EFFECT[5]#3722bfe2
// yass: settings@ConfigCommand::SIDE-EFFECT[7]#b47c3210
// yass: settings@Source::INVARIANT[5]#cbe2a846
func TestConfigCommandParameterLayerPrecedence(t *testing.T) {
	setDefault := func(v *viper.Viper) { v.SetDefault("port", 6000) }
	set := func(v *viper.Viper) { v.Set("port", 9999) }
	const file = "port: 3000\n"
	for _, tc := range []struct {
		name    string
		prefix  string // WithEnvPrefix, when not empty
		env     map[string]string
		config  string
		viper   func(*viper.Viper)
		want    int
		layer   string
		envName string
		lookup  bool // whether the report may call Lookup for the parameter
	}{
		{"1 automatic env over config file", "", map[string]string{"MYAPP_PORT": "7000"}, file, nil, 7000, "env", "MYAPP_PORT", false},
		{"1 automatic env over viper default", "", map[string]string{"MYAPP_PORT": "7000"}, "", setDefault, 7000, "env", "MYAPP_PORT", false},
		{"1 viper Set over automatic env and config file", "", map[string]string{"MYAPP_PORT": "7000"}, file, set, 9999, "viper", "MYAPP_PORT", false},
		{"1 automatic env under a lower-case prefix", "myapp", map[string]string{"MYAPP_PORT": "7000"}, file, nil, 7000, "env", "myapp_PORT", false},
		{"2 bound env over config file", "myapp", map[string]string{"myapp_PORT": "7000"}, file, nil, 7000, "env", "myapp_PORT", false},
		{"2 bound env over viper default", "myapp", map[string]string{"myapp_PORT": "7000"}, "", setDefault, 7000, "env", "myapp_PORT", false},
		{"2 bound env over source", "myapp", map[string]string{"myapp_PORT": "7000"}, "", nil, 7000, "env", "myapp_PORT", false},
		{"2 bound env under a mixed-case prefix", "MyApp", map[string]string{"MyApp_PORT": "7000"}, file, setDefault, 7000, "env", "MyApp_PORT", false},
		{"3 config file over viper default and source", "", nil, file, setDefault, 3000, "config", "MYAPP_PORT", false},
		{"3 viper default over source", "", nil, "", setDefault, 6000, "viper", "MYAPP_PORT", false},
		{"3 viper Set over source", "", nil, "", set, 9999, "viper", "MYAPP_PORT", false},
		{"3 viper Set over a config-file key keeps the Set value", "", nil, file, set, 9999, "config", "MYAPP_PORT", false},
		{"4 source over default", "", nil, "", nil, 5000, "source", "MYAPP_PORT", true},
		{"4 source under a lower-case prefix", "myapp", nil, "", nil, 5000, "source", "myapp_PORT", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfgUnsetenv(t, "MYAPP_PORT", "myapp_PORT", "MyApp_PORT")
			for k, val := range tc.env {
				t.Setenv(k, val)
			}
			src := newRecSource(map[string]any{"myapp.port": json.Number("5000")})
			o := cfgBaseOpts(t, WithSource(src))
			if tc.prefix != "" {
				o = append(o, WithEnvPrefix(tc.prefix))
			}
			if tc.config != "" {
				o = append(o, cfgConfigDir(t, tc.config))
			}
			if tc.viper != nil {
				o = append(o, WithViper(func(v *viper.Viper) error {
					tc.viper(v)
					return nil
				}))
			}
			root, _ := cfgBuild(t, o, cfgRunServe)
			src.reset()

			out, err := cfgDispatch(root, "config", "list")
			if err != nil {
				t.Fatal(err)
			}
			rows := cfgTableRows(t, out)
			wantRow := []string{"port", strconv.Itoa(tc.want), tc.layer, tc.envName, "serve", "listen", "port"}
			if len(rows) != 2 || !reflect.DeepEqual(strings.Fields(rows[1]), wantRow) {
				t.Errorf("list rows = %q, want %v", rows, wantRow)
			}
			for _, args := range [][]string{
				{"config", "--json"}, {"config", "list", "--json"}, {"config", "get", "port", "--json"},
			} {
				doc, _ := cfgJSON(t, root, args...)
				p := cfgOne(t, doc)
				if p["value"] != float64(tc.want) || p["layer"] != tc.layer || p["env"] != tc.envName || p["default"] != float64(8080) {
					t.Errorf("%v: port = %v, want %d from %s under %s", args, p, tc.want, tc.layer, tc.envName)
				}
			}
			if got := src.lookedUp("myapp.port"); got != tc.lookup {
				t.Errorf("Lookup called for the parameter = %v, want %v (lookups %v)", got, tc.lookup, src.looked())
			}

			// Parity: the command resolves what the report showed.
			cfgGot.ran, cfgGot.port = "", 0
			if _, err := cfgDispatch(root, "serve"); err != nil || cfgGot.ran != "serve" {
				t.Fatalf("serve: err %v, ran %q", err, cfgGot.ran)
			}
			if cfgGot.port != tc.want {
				t.Errorf("serve received port %d, but config reported %d from %s", cfgGot.port, tc.want, tc.layer)
			}
		})
	}

	t.Run("5 default", func(t *testing.T) {
		cfgUnsetenv(t, "MYAPP_PORT")
		src := newRecSource(nil)
		root, _ := cfgBuild(t, cfgBaseOpts(t, WithSource(src)), cfgRunServe)
		doc, _ := cfgJSON(t, root, "config", "get", "port", "--json")
		if p := cfgOne(t, doc); p["value"] != float64(8080) || p["layer"] != "default" {
			t.Errorf("port = %v, want the annotation default", p)
		}
		if !src.lookedUp("myapp.port") {
			t.Error("the source was not consulted before the default")
		}
		cfgGot.port = 0
		if _, err := cfgDispatch(root, "serve"); err != nil || cfgGot.port != 8080 {
			t.Errorf("serve: err %v, port %d, want 8080", err, cfgGot.port)
		}
	})

	// The one case ConfigParameterResolution states the report and the
	// dispatch differ in: viper does not say that a value was written with
	// Set, so under a prefix that is not all upper case a Set is not seen
	// behind the bound variable, which step 2 reports.
	t.Run("2 viper Set behind a bound env is not seen", func(t *testing.T) {
		cfgUnsetenv(t, "MYAPP_PORT")
		t.Setenv("myapp_PORT", "7000")
		root, _ := cfgBuild(t, cfgBaseOpts(t, WithEnvPrefix("myapp"), WithViper(func(v *viper.Viper) error {
			set(v)
			return nil
		})), cfgRunServe)
		for _, args := range [][]string{{"config", "list", "--json"}, {"config", "get", "port", "--json"}} {
			doc, _ := cfgJSON(t, root, args...)
			if p := cfgOne(t, doc); p["value"] != float64(7000) || p["layer"] != "env" {
				t.Errorf("%v: port = %v, want the bound variable's 7000 from env", args, p)
			}
		}
		cfgGot.port = 0
		if _, err := cfgDispatch(root, "serve"); err != nil || cfgGot.port != 9999 {
			t.Errorf("serve: err %v, port %d; a Set outranks the environment at dispatch, so want 9999", err, cfgGot.port)
		}
	})
}

// TestConfigCommandParameterEnvName checks the environment name of a plain
// parameter: when the App's environment prefix is empty, the upper-cased flag
// name alone with no leading underscore; otherwise the prefix as given, one
// underscore and that name. The command reads the variable the report names.
//
// yass: settings@ConfigCommand::RETURN[14]#0a46ee81
// yass: settings@ConfigCommand::RETURN[15]#b21c48b4
func TestConfigCommandParameterEnvName(t *testing.T) {
	if got := flagToEnvVar("", "dry-run"); got != "DRY_RUN" {
		t.Errorf("flagToEnvVar with an empty prefix = %q, want DRY_RUN", got)
	}
	// An App whose name is empty and that sets no WithEnvPrefix derives an
	// empty prefix.
	t.Setenv("PORT", "7000")
	cfgUnsetenv(t, "_PORT")
	o := []Option{WithName(""), WithConfigPaths(t.TempDir()), WithConfigName("cfg"), WithSettings(NewSettings()), WithConfigCommand("")}
	root, _ := cfgBuild(t, o, cfgRunServe)
	doc, _ := cfgJSON(t, root, "config", "list", "--json")
	p := cfgRow(t, doc, "port", "serve")
	if p["env"] != "PORT" || p["value"] != float64(7000) || p["layer"] != "env" {
		t.Errorf("port = %v, want env name PORT and its value", p)
	}
	out, err := cfgDispatch(root, "config", "get", "port")
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := cfgField(out, "Env"); got != "PORT" {
		t.Errorf("get port Env = %q, want PORT:\n%s", got, out)
	}
	cfgGot.port = 0
	if _, err := cfgDispatch(root, "serve"); err != nil || cfgGot.port != 7000 {
		t.Errorf("serve: err %v, port %d; the command must read the same variable", err, cfgGot.port)
	}

	// A hyphenated flag: every hyphen of the flag name becomes an underscore
	// in the environment name only, the prefix stays as given, and the
	// variable of that name is the one the report and the command read.
	for _, tc := range []struct {
		name, appName, prefix, env, source string
	}{
		{"default prefix", "myapp", "", "MYAPP_MAX_CONNS", "myapp.max-conns"},
		{"hyphenated app name", "my-app", "", "MY_APP_MAX_CONNS", "my-app.max-conns"},
		{"lower-case prefix", "myapp", "myapp", "myapp_MAX_CONNS", "myapp.max-conns"},
		{"empty prefix", "", "", "MAX_CONNS", ".max-conns"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfgUnsetenv(t, "MYAPP_MAX_CONNS", "MY_APP_MAX_CONNS", "myapp_MAX_CONNS", "MAX_CONNS")
			t.Setenv(tc.env, "12")
			o := []Option{WithName(tc.appName), WithConfigPaths(t.TempDir()), WithConfigName("cfg"), WithSettings(NewSettings()), WithConfigCommand("")}
			if tc.prefix != "" {
				o = append(o, WithEnvPrefix(tc.prefix))
			}
			root, _ := cfgBuild(t, o, cfgRunHyphen)
			doc, _ := cfgJSON(t, root, "config", "list", "--json")
			p := cfgRow(t, doc, "max-conns", "cfg-hyphen")
			want := map[string]any{
				"key": "max-conns", "command": "cfg-hyphen", "env": tc.env, "config_key": "max-conns",
				"source_key": tc.source, "type": "int", "description": "connection limit",
				"default": float64(10), "value": float64(12), "layer": "env", "secret": false,
			}
			if !reflect.DeepEqual(p, want) {
				t.Errorf("max-conns = %v\nwant %v", p, want)
			}
			cfgGot.ran, cfgGot.port = "", 0
			if _, err := cfgDispatch(root, "cfg-hyphen"); err != nil || cfgGot.ran != "cfg-hyphen" || cfgGot.port != 12 {
				t.Errorf("cfg-hyphen: err %v, received %d; want the 12 the report shows under %s", err, cfgGot.port, tc.env)
			}
		})
	}
}

// TestConfigCommandParameterSourcePrefix checks a plain parameter's source
// key under WithSourcePrefix, empty and not: the report shows the derived
// key, reads the source under it, and get accepts it as KEY once no flag name
// matches, while the key the default prefix would give names nothing.
//
// yass: settings@ConfigCommand::INPUT[8]#94b1d57f
// yass: settings@ConfigCommand::RETURN[14]#0a46ee81
// yass: settings@ConfigCommand::RETURN[15]#b21c48b4
// yass: settings@ConfigCommand::ERROR[4]#1ea2f98e
func TestConfigCommandParameterSourcePrefix(t *testing.T) {
	cfgUnsetenv(t, "MYAPP_PORT")
	for _, tc := range []struct{ prefix, key string }{{"", "port"}, {"svc", "svc.port"}} {
		t.Run("prefix "+strconv.Quote(tc.prefix), func(t *testing.T) {
			src := newFakeSource()
			src.vals[tc.key] = json.Number("5000")
			src.vals["myapp.port"] = json.Number("1111") // the default-prefix key, which must be ignored
			root, _ := cfgBuild(t, cfgBaseOpts(t, WithSource(src), WithSourcePrefix(tc.prefix)), cfgRunServe)

			out, err := cfgDispatch(root, "config", "list")
			if err != nil {
				t.Fatal(err)
			}
			if rows := cfgTableRows(t, out); len(rows) != 2 || !reflect.DeepEqual(strings.Fields(rows[1])[:3], []string{"port", "5000", "source"}) {
				t.Errorf("list rows = %q", rows)
			}
			doc, _ := cfgJSON(t, root, "config", "list", "--json")
			if p := cfgRow(t, doc, "port", "serve"); p["source_key"] != tc.key || p["value"] != float64(5000) || p["layer"] != "source" {
				t.Errorf("list: port = %v, want source key %q", p, tc.key)
			}
			var texts []string
			for _, key := range []string{"port", tc.key} {
				out, err := cfgDispatch(root, "config", "get", key)
				if err != nil {
					t.Fatalf("get %s: %v", key, err)
				}
				for label, want := range map[string]string{"Key": "port", "Source key": tc.key, "Value": "5000", "From": "source"} {
					if got, _ := cfgField(out, label); got != want {
						t.Errorf("get %s: %s = %q, want %q:\n%s", key, label, got, want, out)
					}
				}
				texts = append(texts, out)
			}
			if texts[0] != texts[1] {
				t.Errorf("get by flag name and by source key differ:\n%s\n%s", texts[0], texts[1])
			}
			doc, _ = cfgJSON(t, root, "config", "get", tc.key, "--json")
			if p := cfgOne(t, doc); p["key"] != "port" || p["source_key"] != tc.key || p["value"] != float64(5000) {
				t.Errorf("get %s --json = %v", tc.key, p)
			}
			if out, err := cfgDispatch(root, "config", "get", "myapp.port"); !errors.Is(err, ErrUnknownSetting) || out != "" {
				t.Errorf("get myapp.port: %v, output %q; want ErrUnknownSetting under prefix %q", err, out, tc.prefix)
			}
			cfgGot.port = 0
			if _, err := cfgDispatch(root, "serve"); err != nil || cfgGot.port != 5000 {
				t.Errorf("serve: err %v, port %d, want the value under %q", err, cfgGot.port, tc.key)
			}
		})
	}
}

// TestConfigCommandGetTargetsLookup checks which source keys each config
// subcommand looks up: get only the parameters KEY names, whether by flag
// name or by source key and once for each command that declares the flag,
// nothing for a setting, an unknown key or check, and list every plain
// parameter once but never a setting.
//
// yass: settings@ConfigCommand::SIDE-EFFECT[6]#d49d8f75
// yass: settings@Source::INVARIANT[5]#cbe2a846
// yass: settings@ConfigCommand::ERROR[4]#1ea2f98e
func TestConfigCommandGetTargetsLookup(t *testing.T) {
	cfgUnsetenv(t, "MYAPP_PORT", "MYAPP_REGION", "MYAPP_TIMEOUT", "MYAPP_REPLICAS", "MYAPP_COUNT", "MYAPP_RETRIES", "MYAPP_WORKERS", "MYAPP_TOKEN", "MYAPP_MODE")
	reg := NewSettings()
	DefineSetting(reg, "mode", SettingSpec[string]{Default: "drain"})
	src := newRecSource(map[string]any{"myapp.port": 9090, "myapp.workers": 9, "myapp.mode": "fast", "myapp.token": "s3cr3t"})
	o := []Option{WithName("myapp"), WithConfigPaths(t.TempDir()), WithSettings(reg), WithSource(src), WithConfigCommand("")}
	root, _ := cfgBuild(t, o, cfgParamServe, cfgParamAdmin, psOther, cfgRunSecret)

	for _, tc := range []struct {
		args []string
		want []string
	}{
		{[]string{"config", "get", "workers"}, []string{"myapp.workers"}},
		{[]string{"config", "get", "myapp.workers"}, []string{"myapp.workers"}},
		// Two commands declare port and get reports both rows, so the key
		// they share is looked up once for each, and no other key at all.
		{[]string{"config", "get", "port"}, []string{"myapp.port", "myapp.port"}},
		{[]string{"config", "get", "myapp.port"}, []string{"myapp.port", "myapp.port"}},
		{[]string{"config", "get", "port", "--json"}, []string{"myapp.port", "myapp.port"}},
		{[]string{"config", "get", "token"}, []string{"myapp.token"}},
		{[]string{"config", "get", "mode"}, nil},       // a setting: the registry already holds it
		{[]string{"config", "get", "myapp.mode"}, nil}, // the same setting by source key
		{[]string{"config", "check", "mode", "x"}, nil},
	} {
		src.reset()
		if _, err := cfgDispatch(root, tc.args...); err != nil {
			t.Fatalf("%v: %v", tc.args, err)
		}
		if got := src.looked(); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%v: Lookup called with %v, want %v", tc.args, got, tc.want)
		}
	}

	src.reset()
	if out, err := cfgDispatch(root, "config", "get", "nope"); !errors.Is(err, ErrUnknownSetting) || out != "" {
		t.Errorf("get nope: %v, output %q; want ErrUnknownSetting", err, out)
	}
	if got := src.looked(); len(got) != 0 {
		t.Errorf("get nope: Lookup called with %v, want no call", got)
	}

	// The listing reads each plain parameter's key, once per row, and no
	// setting's.
	wantList := []string{
		"myapp.count", "myapp.port", "myapp.port", "myapp.region", "myapp.replicas",
		"myapp.retries", "myapp.timeout", "myapp.token", "myapp.workers",
	}
	for _, args := range [][]string{{"config"}, {"config", "list"}, {"config", "list", "--json"}} {
		src.reset()
		if _, err := cfgDispatch(root, args...); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		got := src.looked()
		sort.Strings(got)
		if !reflect.DeepEqual(got, wantList) {
			t.Errorf("%v: Lookup called with %v, want %v", args, got, wantList)
		}
	}
}

// TestConfigCommandNoLookupWhenHigherLayer checks that a parameter an
// environment variable, the config file or a viper value supplies is never
// looked up in the Source, by list or by get, while the parameters beside it
// that nothing supplies still are.
//
// yass: settings@ConfigCommand::SIDE-EFFECT[7]#b47c3210
// yass: settings@Source::INVARIANT[5]#cbe2a846
func TestConfigCommandNoLookupWhenHigherLayer(t *testing.T) {
	for _, tc := range []struct {
		name  string
		env   map[string]string
		opts  func(t *testing.T) []Option
		value string
		layer string
	}{
		{"automatic env", map[string]string{"MYAPP_PORT": "7000"}, nil, "7000", "env"},
		{"unusable automatic env", map[string]string{"MYAPP_PORT": "abc"}, nil, "abc", "env"},
		{"bound env", map[string]string{"myapp_PORT": "7000"}, func(*testing.T) []Option { return []Option{WithEnvPrefix("myapp")} }, "7000", "env"},
		{"config file", nil, func(t *testing.T) []Option { return []Option{cfgConfigDir(t, "port: 3000\n")} }, "3000", "config"},
		{"viper default", nil, func(*testing.T) []Option {
			return []Option{WithViper(func(v *viper.Viper) error {
				v.SetDefault("port", 6000)
				return nil
			})}
		}, "6000", "viper"},
		{"viper Set", nil, func(*testing.T) []Option {
			return []Option{WithViper(func(v *viper.Viper) error {
				v.Set("port", 9999)
				return nil
			})}
		}, "9999", "viper"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfgUnsetenv(t, "MYAPP_PORT", "myapp_PORT", "MYAPP_REGION", "myapp_REGION")
			for k, val := range tc.env {
				t.Setenv(k, val)
			}
			src := newRecSource(map[string]any{"myapp.port": 5000, "myapp.region": "eu"})
			var extra []Option
			if tc.opts != nil {
				extra = tc.opts(t)
			}
			root, _ := cfgBuild(t, cfgBaseOpts(t, append(extra, WithSource(src))...), cfgParamServe)
			src.reset()
			for _, args := range [][]string{
				{"config"}, {"config", "--json"}, {"config", "list"}, {"config", "list", "--json"},
				{"config", "get", "port"}, {"config", "get", "myapp.port"}, {"config", "get", "port", "--json"},
			} {
				if _, err := cfgDispatch(root, args...); err != nil {
					t.Fatalf("%v: %v", args, err)
				}
			}
			if src.lookedUp("myapp.port") {
				t.Errorf("Lookup called for a parameter %s supplies: %v", tc.layer, src.looked())
			}
			if !src.lookedUp("myapp.region") {
				t.Errorf("the listing never looked up the parameter nothing supplies: %v", src.looked())
			}
			out, err := cfgDispatch(root, "config", "get", "port")
			if err != nil {
				t.Fatal(err)
			}
			if got, _ := cfgField(out, "Value"); got != tc.value {
				t.Errorf("Value = %q, want %s:\n%s", got, tc.value, out)
			}
			if got, _ := cfgField(out, "From"); got != tc.layer {
				t.Errorf("From = %q, want %s:\n%s", got, tc.layer, out)
			}
			out, _ = cfgDispatch(root, "config", "get", "region")
			if got, _ := cfgField(out, "From"); got != "source" {
				t.Errorf("region From = %q, want source:\n%s", got, out)
			}
		})
	}
}

// TestConfigCommandRejectedSourceValueQuiet checks that a Source value that
// does not convert makes the report fall back to the annotation default
// without a warning, on the WithLogger logger and on slog.Default alike,
// while the command's own dispatch still warns.
//
// yass: settings@ConfigCommand::SIDE-EFFECT[4]#8b2f5f76
// yass: settings@ConfigCommand::SIDE-EFFECT[5]#3722bfe2
// yass: settings@ConfigCommand::RETURN[15]#b21c48b4
func TestConfigCommandRejectedSourceValueQuiet(t *testing.T) {
	cfgUnsetenv(t, "MYAPP_PORT", "MYAPP_REGION", "MYAPP_TIMEOUT", "MYAPP_REPLICAS", "MYAPP_COUNT", "MYAPP_RETRIES")
	vals := map[string]any{
		"myapp.port":     "not-an-int",
		"myapp.timeout":  15,               // a bare number is no duration
		"myapp.region":   []string{"a"},    // a list is no string
		"myapp.replicas": json.Number("7"), // converts
	}
	reports := [][]string{
		{"config"}, {"config", "list"}, {"config", "list", "--json"},
		{"config", "get", "port"}, {"config", "get", "myapp.port"}, {"config", "get", "timeout"},
		{"config", "get", "region"}, {"config", "get", "port", "--json"},
	}
	check := func(t *testing.T, root *cobra.Command) {
		t.Helper()
		doc, _ := cfgJSON(t, root, "config", "--json")
		for key, want := range map[string]any{"port": float64(8080), "timeout": "5s", "region": ""} {
			if p := cfgRow(t, doc, key, "cfg-serve"); p["value"] != want || p["layer"] != "default" {
				t.Errorf("%s = %v, want the annotation default %v at layer default", key, p, want)
			}
		}
		if p := cfgRow(t, doc, "replicas", "cfg-serve"); p["value"] != float64(7) || p["layer"] != "source" {
			t.Errorf("replicas = %v, want the converted source value", p)
		}
		out, err := cfgDispatch(root, "config", "get", "port")
		if err != nil {
			t.Fatal(err)
		}
		if v, _ := cfgField(out, "Value"); v != "8080" || strings.Contains(out, "not-an-int") {
			t.Errorf("get port shows the rejected value:\n%s", out)
		}
		if from, _ := cfgField(out, "From"); from != "default" {
			t.Errorf("get port From = %q, want default", from)
		}
	}

	t.Run("WithLogger", func(t *testing.T) {
		logger, buf, mu := captureLogger()
		root, _ := cfgBuild(t, cfgBaseOpts(t, WithSource(newRecSource(vals)), WithLogger(logger)), cfgParamServe)
		logged := func() string {
			mu.Lock()
			defer mu.Unlock()
			return buf.String()
		}
		for _, args := range reports {
			if _, err := cfgDispatch(root, args...); err != nil {
				t.Fatalf("%v: %v", args, err)
			}
			if got := logged(); got != "" {
				t.Fatalf("%v logged:\n%s", args, got)
			}
		}
		check(t, root)
		if got := logged(); got != "" {
			t.Fatalf("the report logged:\n%s", got)
		}

		// The logger is the one dispatch warns through, so its silence above
		// is the config command's, not the test's.
		if _, err := cfgDispatch(root, "cfg-serve"); err != nil {
			t.Fatal(err)
		}
		warned := logged()
		if n := strings.Count(warned, "rejected source value"); n != 3 {
			t.Fatalf("dispatch logged %d warnings, want 3:\n%s", n, warned)
		}
		for _, args := range reports[:4] {
			if _, err := cfgDispatch(root, args...); err != nil {
				t.Fatalf("%v: %v", args, err)
			}
		}
		if got := logged(); got != warned {
			t.Errorf("a report after the dispatch logged more:\n%s", strings.TrimPrefix(got, warned))
		}
	})

	t.Run("slog.Default", func(t *testing.T) {
		logger, buf, mu := captureLogger()
		prev := slog.Default()
		slog.SetDefault(logger)
		defer slog.SetDefault(prev)
		root, _ := cfgBuild(t, cfgBaseOpts(t, WithSource(newRecSource(vals))), cfgParamServe)
		for _, args := range reports {
			if _, err := cfgDispatch(root, args...); err != nil {
				t.Fatalf("%v: %v", args, err)
			}
		}
		check(t, root)
		mu.Lock()
		defer mu.Unlock()
		if buf.Len() != 0 {
			t.Errorf("the report logged to slog.Default:\n%s", buf.String())
		}
	})
}

// cfgRawDoc decodes a JSON report keeping every member's own text, so a test
// can tell [] from null and from an absent member.
func cfgRawDoc(t *testing.T, out string) map[string]json.RawMessage {
	t.Helper()
	var doc map[string]json.RawMessage
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return doc
}

// TestConfigCommandEmptyArrays checks that settings and parameters are JSON
// arrays whatever they hold, [] when empty, and that the text table has the
// COMMAND column exactly when the report holds a plain parameter: the
// five-column table, byte for byte and with no empty column, for settings
// alone, for functions that have no plain parameter and for no row at all,
// and the six-column one as soon as one plain parameter is reported, even
// with no setting beside it.
//
// yass: settings@ConfigCommand::RETURN[22]#8d567444
// yass: settings@ConfigCommand::RETURN[23]#73748cbf
// yass: settings@ConfigCommand::RETURN[1]#5657a40f
// yass: settings@ConfigCommand::RETURN[2]#b87354bc
func TestConfigCommandEmptyArrays(t *testing.T) {
	cfgUnsetenv(t, "MYAPP_PORT", "MYAPP_A", "MYAPP_WORKERS")
	with := NewSettings()
	DefineSetting(with, "a", SettingSpec[int]{Default: 1, Desc: "a setting"})
	five := []string{"KEY", "VALUE", "FROM", "ENV", "DESCRIPTION"}
	six := []string{"KEY", "VALUE", "FROM", "ENV", "COMMAND", "DESCRIPTION"}
	for _, tc := range []struct {
		name       string
		reg        *Settings
		fns        []any
		settings   int
		parameters int
		table      [][]string // the cells of every table line, header row first
	}{
		{"settings only", with, nil, 1, 0, [][]string{
			five,
			{"a", "1", "default", "MYAPP_A", "a setting"},
		}},
		// A live parameter, a flag of an unsupported type and a positional
		// argument: functions are passed, but no plain parameter is reported.
		{"functions without a plain parameter", NewSettings(), []any{output46NoPlain}, 1, 0, [][]string{
			five,
			{"workers", "3", "default", "MYAPP_WORKERS", "how many workers"},
		}},
		{"neither", NewSettings(), nil, 0, 0, [][]string{five}},
		{"parameters only", NewSettings(), []any{cfgRunServe}, 0, 1, [][]string{
			six,
			{"port", "8080", "default", "MYAPP_PORT", "serve", "listen port"},
		}},
		{"both", with, []any{cfgRunServe}, 1, 1, [][]string{
			six,
			{"a", "1", "default", "MYAPP_A", "", "a setting"},
			{"port", "8080", "default", "MYAPP_PORT", "serve", "listen port"},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := []Option{WithName("myapp"), WithConfigPaths(t.TempDir()), WithSettings(tc.reg), WithConfigCommand("")}
			for _, cmd := range [][]string{{"config"}, {"config", "list"}} {
				root, _ := cfgBuild(t, o, tc.fns...)
				out, err := cfgDispatch(root, cmd...)
				if err != nil {
					t.Fatal(err)
				}
				want := output46Table(tc.table...)
				if got := cfgBody(t, out); got != want {
					t.Errorf("%v table:\n%s\nwant:\n%s", cmd, got, want)
				}
				if hasCommand := strings.Contains(cfgTableRows(t, out)[0], "COMMAND"); hasCommand != (tc.parameters > 0) {
					t.Errorf("%v: COMMAND column present = %v with %d plain parameters:\n%s", cmd, hasCommand, tc.parameters, out)
				}

				out, err = cfgDispatch(root, append(append([]string{}, cmd...), "--json")...)
				if err != nil {
					t.Fatal(err)
				}
				raw := cfgRawDoc(t, out)
				for member, n := range map[string]int{"settings": tc.settings, "parameters": tc.parameters} {
					text, present := raw[member]
					if !present {
						t.Fatalf("%v --json omits %s:\n%s", cmd, member, out)
					}
					var arr []json.RawMessage
					if err := json.Unmarshal(text, &arr); err != nil || arr == nil || len(arr) != n {
						t.Errorf("%v --json: %s = %s, want an array of %d", cmd, member, text, n)
					}
					if n == 0 && (string(text) != "[]" || !strings.Contains(out, `"`+member+`": []`)) {
						t.Errorf("%v --json: empty %s is written %s, want []:\n%s", cmd, member, text, out)
					}
				}
			}
		})
	}
}

// TestConfigCommandUnsetStringSlice checks that a []string parameter no layer
// supplies reports an empty non-nil slice as its default and its value, [] in
// both forms and never null, whatever its annotation default text says, and
// that the command receives the same; and that a layer holding the key with
// nothing viper's string-slice getter can return, a nil slice written with
// Set or SetDefault or a config-file entry that is no list, is reported []
// too.
//
// yass: settings@ConfigCommand::RETURN[24]#0e968305
// yass: settings@ConfigCommand::RETURN[3]#2b2f92e9
func TestConfigCommandUnsetStringSlice(t *testing.T) {
	cfgUnsetenv(t, "MYAPP_TAGS", "MYAPP_LABELS", "MYAPP_PORT", "MYAPP_HOST",
		"MYAPP_VERBOSE", "MYAPP_LEVEL", "MYAPP_SIZE", "MYAPP_RATIO", "MYAPP_NAME", "MYAPP_WAIT")
	// A source that lacks the keys is still no layer.
	root, _ := cfgBuild(t, cfgBaseOpts(t, WithSource(newFakeSource())), cfgParamBound, cfgRunTypes)

	out, err := cfgDispatch(root, "config", "list")
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, row := range cfgTableRows(t, out) {
		f := strings.Fields(row)
		if f[0] == "tags" || f[0] == "labels" {
			found++
			if f[1] != "[]" || f[2] != "default" {
				t.Errorf("row %q, want the value [] from default", row)
			}
		}
	}
	if found != 2 {
		t.Errorf("found %d []string rows, want 2:\n%s", found, out)
	}

	for _, key := range []string{"tags", "labels"} {
		out, err := cfgDispatch(root, "config", "get", key)
		if err != nil {
			t.Fatal(err)
		}
		for _, label := range []string{"Default", "Value"} {
			if got, _ := cfgField(out, label); got != "[]" {
				t.Errorf("get %s: %s = %q, want []:\n%s", key, label, got, out)
			}
		}
	}

	_, js := cfgJSON(t, root, "config", "list", "--json")
	var rows []map[string]json.RawMessage
	if err := json.Unmarshal(cfgRawDoc(t, js)["parameters"], &rows); err != nil {
		t.Fatal(err)
	}
	found = 0
	for _, row := range rows {
		if k := string(row["key"]); k == `"tags"` || k == `"labels"` {
			found++
			if string(row["default"]) != "[]" || string(row["value"]) != "[]" || string(row["type"]) != `"[]string"` {
				t.Errorf("%s: default %s, value %s; want [] for both", k, row["default"], row["value"])
			}
		}
	}
	if found != 2 {
		t.Errorf("found %d []string objects, want 2:\n%s", found, js)
	}
	for _, key := range []string{"tags", "labels"} {
		_, js := cfgJSON(t, root, "config", "get", key, "--json")
		var ps []map[string]json.RawMessage
		if err := json.Unmarshal(cfgRawDoc(t, js)["parameters"], &ps); err != nil || len(ps) != 1 {
			t.Fatalf("get %s --json: parameters is not an array of one object: %v\n%s", key, err, js)
		}
		p := ps[0]
		if string(p["default"]) != "[]" || string(p["value"]) != "[]" {
			t.Errorf("get %s --json: default %s, value %s; want [] for both", key, p["default"], p["value"])
		}
		if strings.Contains(js, `"default": null`) || strings.Contains(js, `"value": null`) {
			t.Errorf("get %s --json writes null:\n%s", key, js)
		}
	}

	cfgGot.types = cfgTypesArgs{}
	if _, err := cfgDispatch(root, "cfg-types"); err != nil {
		t.Fatal(err)
	}
	if got := cfgGot.types.labels; got == nil || len(got) != 0 {
		t.Errorf("cfg-types received labels %#v, want the empty non-nil slice the report shows", got)
	}

	// A layer that holds the key with nothing viper's string-slice getter can
	// return is reported the same way: [] and never null.
	for _, tc := range []struct {
		name  string
		opt   func(t *testing.T) Option
		layer string
	}{
		{"nil viper default", func(*testing.T) Option {
			return WithViper(func(v *viper.Viper) error {
				v.SetDefault("tags", []string(nil))
				return nil
			})
		}, "viper"},
		{"nil viper Set", func(*testing.T) Option {
			return WithViper(func(v *viper.Viper) error {
				v.Set("tags", []string(nil))
				return nil
			})
		}, "viper"},
		{"uncastable config file entry", func(t *testing.T) Option {
			return cfgConfigDir(t, "tags: {a: 1}\n")
		}, "config"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, _ := cfgBuild(t, cfgBaseOpts(t, tc.opt(t)), cfgParamBound)
			for _, args := range [][]string{{"config", "list", "--json"}, {"config", "get", "tags", "--json"}} {
				_, js := cfgJSON(t, root, args...)
				var rows []map[string]json.RawMessage
				if err := json.Unmarshal(cfgRawDoc(t, js)["parameters"], &rows); err != nil {
					t.Fatalf("%v: %v\n%s", args, err, js)
				}
				var p map[string]json.RawMessage
				for _, row := range rows {
					if string(row["key"]) == `"tags"` {
						p = row
					}
				}
				if p == nil {
					t.Fatalf("%v: no tags parameter:\n%s", args, js)
				}
				if string(p["value"]) != "[]" || string(p["default"]) != "[]" || string(p["layer"]) != `"`+tc.layer+`"` {
					t.Errorf("%v: tags value %s, default %s, from %s; want [] for both from %q", args, p["value"], p["default"], p["layer"], tc.layer)
				}
				if !strings.Contains(js, `"value": []`) || strings.Contains(js, `"value": null`) {
					t.Errorf("%v writes the tags value as null, want []:\n%s", args, js)
				}
			}
			// The text form shows the same empty slice.
			out, err := cfgDispatch(root, "config", "get", "tags")
			if err != nil {
				t.Fatal(err)
			}
			if got, _ := cfgField(out, "Value"); got != "[]" {
				t.Errorf("get tags Value = %q, want []:\n%s", got, out)
			}
			if got, _ := cfgField(out, "From"); got != tc.layer {
				t.Errorf("get tags From = %q, want %s:\n%s", got, tc.layer, out)
			}
		})
	}
}

// cfgEmptyStringer is a value whose String method returns the empty text.
type cfgEmptyStringer struct{}

func (cfgEmptyStringer) String() string { return "" }

// TestConfigCommandParameterStringerValue checks that a parameter value is
// formatted from the value itself, as a setting's is: a fmt.Stringer an
// embedder wrote into viper is the text String returns in JSON and
// fmt.Sprint's text in the table, so one returning "" gives an empty cell,
// not the "" that only an empty string value shows.
//
// yass: settings@ConfigCommand::RETURN[3]#2b2f92e9
// yass: settings@ConfigCommand::RETURN[15]#b21c48b4
// yass: settings@ConfigCommand::RETURN[20]#46bba64f
// yass: settings@ConfigCommand::ERROR[11]#cce2126a
func TestConfigCommandParameterStringerValue(t *testing.T) {
	cfgUnsetenv(t, "MYAPP_PORT")
	if got := textValue(cfgEmptyStringer{}); got != "" {
		t.Errorf("textValue of the empty Stringer = %q, want an empty cell", got)
	}
	for _, tc := range []struct {
		name string
		val  any
		text string
		js   any
	}{
		{"empty Stringer", cfgEmptyStringer{}, "", ""},
		{"Stringer", stringerVal{4}, "n=4", "n=4"},
		{"Stringer with a tab", tabStringer{}, `"a\tb"`, "a\tb"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, _ := cfgBuild(t, cfgBaseOpts(t, WithViper(func(v *viper.Viper) error {
				v.Set("port", tc.val)
				return nil
			})), cfgRunServe)

			out, err := cfgDispatch(root, "config", "get", "port")
			if err != nil {
				t.Fatal(err)
			}
			if got, ok := cfgField(out, "Value"); !ok || got != tc.text {
				t.Errorf("get port Value = %q (present %v), want %q:\n%s", got, ok, tc.text, out)
			}
			if got, _ := cfgField(out, "From"); got != "viper" {
				t.Errorf("get port From = %q, want viper", got)
			}
			if n := strings.Count(out, "\n"); n != 14 {
				t.Errorf("get port wrote %d lines, want 14:\n%s", n, out)
			}

			out, err = cfgDispatch(root, "config", "list")
			if err != nil {
				t.Fatal(err)
			}
			rows := cfgTableRows(t, out)
			want := []string{"port", "viper", "MYAPP_PORT", "serve", "listen", "port"}
			if tc.text != "" {
				want = append([]string{"port", tc.text}, want[1:]...)
			}
			if len(rows) != 2 || !reflect.DeepEqual(strings.Fields(rows[1]), want) {
				t.Errorf("list rows = %q, want the cells %q", rows, want)
			}

			for _, args := range [][]string{{"config", "list", "--json"}, {"config", "get", "port", "--json"}} {
				doc, _ := cfgJSON(t, root, args...)
				if p := cfgOne(t, doc); p["value"] != tc.js || p["layer"] != "viper" {
					t.Errorf("%v: port = %v, want the String text %q", args, p, tc.js)
				}
			}
		})
	}
}

type tabStringer struct{}

func (tabStringer) String() string { return "a\tb" }

// cfgTypeKeys are the flag names of the cfg-types parameters.
var cfgTypeKeys = []string{"verbose", "level", "size", "ratio", "name", "wait", "labels"}

func cfgTypeUnset(t *testing.T) {
	t.Helper()
	for _, k := range cfgTypeKeys {
		cfgUnsetenv(t, "MYAPP_"+strings.ToUpper(k), "myapp_"+strings.ToUpper(k))
	}
}

// TestConfigCommandParameterTypes exercises a plain parameter of each of the
// seven ParameterTypes at every layer: the report shows the type, the default
// and the converted value, and the command, dispatched on the same root,
// receives that value.
//
// yass: settings@ConfigCommand::RETURN[10]#27445afb
// yass: settings@ConfigCommand::RETURN[14]#0a46ee81
// yass: settings@ConfigCommand::RETURN[15]#b21c48b4
// yass: settings@ConfigCommand::RETURN[19]#6a0e359d
// yass: settings@ConfigCommand::RETURN[3]#2b2f92e9
// yass: settings@ConfigCommand::SIDE-EFFECT[5]#3722bfe2
func TestConfigCommandParameterTypes(t *testing.T) {
	types := map[string]string{
		"verbose": "bool", "level": "int", "size": "int64", "ratio": "float64",
		"name": "string", "wait": "time.Duration", "labels": "[]string",
	}
	defaults := map[string]any{
		"verbose": true, "level": float64(2), "size": float64(1024), "ratio": 1.5,
		"name": "anon", "wait": "5s", "labels": []any{},
	}
	supplied := map[string]any{
		"verbose": false, "level": float64(3), "size": float64(1099511627776), "ratio": 2.5,
		"name": "bob", "wait": "1m30s", "labels": []any{"a", "b"},
	}
	suppliedArgs := cfgTypesArgs{false, 3, 1 << 40, 2.5, "bob", 90 * time.Second, []string{"a", "b"}}
	zeros := map[string]any{
		"verbose": false, "level": float64(0), "size": float64(0), "ratio": float64(0),
		"name": " ", "wait": "0s", "labels": []any{},
	}
	zeroArgs := cfgTypesArgs{false, 0, 0, 0, " ", 0, []string{}}
	envText := map[string]string{
		"verbose": "false", "level": "3", "size": "1099511627776", "ratio": "2.5",
		"name": "bob", "wait": "90s", "labels": "a b",
	}
	blank := map[string]string{
		"verbose": " ", "level": "", "size": "  ", "ratio": "\t",
		"name": " ", "wait": " \t", "labels": "  ",
	}
	envFor := func(prefix string, text map[string]string) map[string]string {
		out := map[string]string{}
		for k, v := range text {
			out[prefix+"_"+strings.ToUpper(k)] = v
		}
		return out
	}
	const file = "verbose: false\nlevel: 3\nsize: 1099511627776\nratio: 2.5\nname: bob\nwait: 90s\nlabels: [a, b]\n"
	source := map[string]any{
		"myapp.verbose": "false", "myapp.level": json.Number("3"), "myapp.size": int64(1 << 40),
		"myapp.ratio": json.Number("2.5"), "myapp.name": "bob", "myapp.wait": "90s", "myapp.labels": []any{"a", "b"},
	}
	viperVals := func(v *viper.Viper) error {
		v.SetDefault("verbose", "false")
		v.SetDefault("level", "3")
		v.SetDefault("size", int64(1<<40))
		v.SetDefault("ratio", 2.5)
		v.SetDefault("name", "bob")
		v.SetDefault("wait", 90*time.Second)
		v.SetDefault("labels", []string{"a", "b"})
		return nil
	}

	for _, tc := range []struct {
		name  string
		opts  func(t *testing.T) []Option
		env   map[string]string
		want  map[string]any
		layer string
		args  cfgTypesArgs
	}{
		{"default", nil, nil, defaults, "default", cfgTypesArgs{true, 2, 1024, 1.5, "anon", 5 * time.Second, []string{}}},
		{"automatic env", nil, envFor("MYAPP", envText), supplied, "env", suppliedArgs},
		{"bound env", func(*testing.T) []Option { return []Option{WithEnvPrefix("myapp")} }, envFor("myapp", envText), supplied, "env", suppliedArgs},
		{"config file", func(t *testing.T) []Option { return []Option{cfgConfigDir(t, file)} }, nil, supplied, "config", suppliedArgs},
		{"viper default", func(*testing.T) []Option { return []Option{WithViper(viperVals)} }, nil, supplied, "viper", suppliedArgs},
		{"source", func(*testing.T) []Option { return []Option{WithSource(newRecSource(source))} }, nil, supplied, "source", suppliedArgs},
		{"blank automatic env under WithAllowEmptyEnv", func(*testing.T) []Option { return []Option{WithAllowEmptyEnv(true)} },
			envFor("MYAPP", blank), zeros, "env", zeroArgs},
		{"blank bound env under WithAllowEmptyEnv", func(*testing.T) []Option { return []Option{WithAllowEmptyEnv(true), WithEnvPrefix("myapp")} },
			envFor("myapp", blank), zeros, "env", zeroArgs},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfgTypeUnset(t)
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			var extra []Option
			if tc.opts != nil {
				extra = tc.opts(t)
			}
			root, _ := cfgBuild(t, cfgBaseOpts(t, extra...), cfgRunTypes, cfgParamExcl)
			doc, js := cfgJSON(t, root, "config", "list", "--json")
			if len(doc.Parameters) != 8 { // the seven types and cfg-excl's one plain flag
				t.Fatalf("%d parameters, want 8:\n%s", len(doc.Parameters), js)
			}
			for _, key := range cfgTypeKeys {
				p := cfgRow(t, doc, key, "cfg-types")
				if p["type"] != types[key] || !reflect.DeepEqual(p["default"], defaults[key]) {
					t.Errorf("%s: type %v, default %#v; want %s, %#v", key, p["type"], p["default"], types[key], defaults[key])
				}
				if !reflect.DeepEqual(p["value"], tc.want[key]) || p["layer"] != tc.layer {
					t.Errorf("%s: value %#v from %v; want %#v from %s", key, p["value"], p["layer"], tc.want[key], tc.layer)
				}
				got, _ := cfgJSON(t, root, "config", "get", key, "--json")
				if one := cfgOne(t, got); !reflect.DeepEqual(one, p) {
					t.Errorf("get %s = %v, list has %v", key, one, p)
				}
			}

			cfgGot.ran, cfgGot.types = "", cfgTypesArgs{}
			if _, err := cfgDispatch(root, "cfg-types"); err != nil || cfgGot.ran != "cfg-types" {
				t.Fatalf("cfg-types: err %v, ran %q", err, cfgGot.ran)
			}
			if !reflect.DeepEqual(cfgGot.types, tc.args) {
				t.Errorf("cfg-types received %+v, but config reported %+v", cfgGot.types, tc.args)
			}
		})
	}

	// The text form of each type, from the config file.
	t.Run("text", func(t *testing.T) {
		cfgTypeUnset(t)
		root, _ := cfgBuild(t, cfgBaseOpts(t, cfgConfigDir(t, file)), cfgRunTypes)
		out, err := cfgDispatch(root, "config", "list")
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]string{
			"verbose": "false", "level": "3", "size": "1099511627776", "ratio": "2.5",
			"name": "bob", "wait": "1m30s",
		}
		rows := cfgTableRows(t, out)
		if len(rows) != 8 {
			t.Fatalf("%d table lines, want 8:\n%s", len(rows), out)
		}
		for _, row := range rows[1:] {
			f := strings.Fields(row)
			if f[0] == "labels" {
				if !strings.HasPrefix(strings.TrimPrefix(row, "labels"), strings.Repeat(" ", 2)) || !strings.Contains(row, "[a b]") {
					t.Errorf("labels row = %q, want the value [a b]", row)
				}
				continue
			}
			if f[1] != want[f[0]] || f[2] != "config" {
				t.Errorf("row %q, want %s from config", row, want[f[0]])
			}
		}
	})

	// Without WithAllowEmptyEnv an empty variable is unset, so the next layer
	// answers.
	t.Run("empty env is unset by default", func(t *testing.T) {
		cfgTypeUnset(t)
		t.Setenv("MYAPP_LEVEL", "")
		t.Setenv("MYAPP_NAME", "")
		root, _ := cfgBuild(t, cfgBaseOpts(t), cfgRunTypes)
		doc, _ := cfgJSON(t, root, "config", "list", "--json")
		for key, want := range map[string]any{"level": float64(2), "name": "anon"} {
			if p := cfgRow(t, doc, key, "cfg-types"); p["value"] != want || p["layer"] != "default" {
				t.Errorf("%s = %v, want the default %v", key, p, want)
			}
		}
	})
}

// TestConfigCommandParameterRejectedValue checks that a value the parameter's
// conversion rejects is reported as it is, at the layer that holds it, for an
// AutomaticEnv variable, a bound-name variable and a config-file entry, while
// the command itself refuses to run on it.
//
// yass: settings@ConfigCommand::RETURN[15]#b21c48b4
// yass: settings@ConfigCommand::ERROR[11]#cce2126a
func TestConfigCommandParameterRejectedValue(t *testing.T) {
	bad := map[string]string{"verbose": "maybe", "level": "abc", "size": "1.5", "ratio": "x", "wait": "soon"}
	for _, tc := range []struct {
		name   string
		prefix string
		file   bool
		layer  string
	}{
		{"automatic env", "MYAPP", false, "env"},
		{"bound env", "myapp", false, "env"},
		{"config file", "", true, "config"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfgTypeUnset(t)
			o := cfgBaseOpts(t)
			if tc.file {
				var body strings.Builder
				for k, v := range bad {
					fmt.Fprintf(&body, "%s: %q\n", k, v)
				}
				o = append(o, cfgConfigDir(t, body.String()))
			} else {
				for k, v := range bad {
					t.Setenv(tc.prefix+"_"+strings.ToUpper(k), v)
				}
				if tc.prefix != "MYAPP" {
					o = append(o, WithEnvPrefix(tc.prefix))
				}
			}
			root, _ := cfgBuild(t, o, cfgRunTypes)
			doc, _ := cfgJSON(t, root, "config", "list", "--json")
			for key, raw := range bad {
				p := cfgRow(t, doc, key, "cfg-types")
				if p["value"] != raw || p["layer"] != tc.layer {
					t.Errorf("%s = %v, want the raw value %q at layer %s", key, p, raw, tc.layer)
				}
				out, err := cfgDispatch(root, "config", "get", key)
				if err != nil {
					t.Fatalf("get %s: %v", key, err)
				}
				if got, _ := cfgField(out, "Value"); got != raw {
					t.Errorf("get %s Value = %q, want %q", key, got, raw)
				}
				if got, _ := cfgField(out, "From"); got != tc.layer {
					t.Errorf("get %s From = %q, want %s", key, got, tc.layer)
				}
			}
			// The untouched parameters keep their defaults.
			if p := cfgRow(t, doc, "name", "cfg-types"); p["value"] != "anon" || p["layer"] != "default" {
				t.Errorf("name = %v, want its default", p)
			}
			cfgGot.ran = ""
			if _, err := cfgDispatch(root, "cfg-types"); err == nil || cfgGot.ran != "" || !strings.Contains(err.Error(), `venom: flag "verbose"`) {
				t.Errorf("cfg-types: err %v, ran %q; want the command's own rejection", err, cfgGot.ran)
			}
		})
	}
}

// TestConfigCommandParameterSecretRawValue checks that a @secret parameter's
// value stays redacted when it is the raw text its conversion rejected, at
// every layer that can hold one, and that a rejected Source value neither
// shows nor replaces the default, nor is logged.
//
// yass: settings@ConfigCommand::RETURN[16]#80071f2c
// yass: settings@ConfigCommand::RETURN[15]#b21c48b4
// yass: settings@ConfigCommand::SIDE-EFFECT[4]#8b2f5f76
func TestConfigCommandParameterSecretRawValue(t *testing.T) {
	for _, tc := range []struct {
		name  string
		env   map[string]string
		opts  func(t *testing.T) []Option
		pin   any
		layer string
	}{
		{"automatic env", map[string]string{"MYAPP_PIN": "hunter2"}, nil, "****", "env"},
		{"bound env", map[string]string{"myapp_PIN": "hunter2"}, func(*testing.T) []Option { return []Option{WithEnvPrefix("myapp")} }, "****", "env"},
		{"config file", nil, func(t *testing.T) []Option { return []Option{cfgConfigDir(t, "pin: hunter2\n")} }, "****", "config"},
		{"viper Set", nil, func(*testing.T) []Option {
			return []Option{WithViper(func(v *viper.Viper) error {
				v.Set("pin", "hunter2")
				return nil
			})}
		}, "****", "viper"},
		{"usable env", map[string]string{"MYAPP_PIN": "4321"}, nil, "****", "env"},
		{"blank env", map[string]string{"MYAPP_PIN": " "}, func(*testing.T) []Option { return []Option{WithAllowEmptyEnv(true)} }, float64(0), "env"},
		{"rejected source", nil, func(*testing.T) []Option {
			return []Option{WithSource(newRecSource(map[string]any{"myapp.pin": "hunter2"}))}
		}, float64(0), "default"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfgUnsetenv(t, "MYAPP_PIN", "myapp_PIN", "MYAPP_TTL", "myapp_TTL")
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			var extra []Option
			if tc.opts != nil {
				extra = tc.opts(t)
			}
			logger, buf, mu := captureLogger()
			root, _ := cfgBuild(t, cfgBaseOpts(t, append(extra, WithLogger(logger))...), cfgRunPin)
			// Each report is searched beneath its header, or in its
			// parameters member: the header holds t.TempDir paths, whose
			// random digits may spell 4321.
			var all strings.Builder
			for _, args := range [][]string{
				{"config"}, {"config", "list"}, {"config", "get", "pin"}, {"config", "get", "myapp.pin"},
				{"config", "list", "--json"}, {"config", "get", "pin", "--json"},
			} {
				out, err := cfgDispatch(root, args...)
				if err != nil {
					t.Fatalf("%v: %v", args, err)
				}
				all.WriteString(cfgReport(t, args, out))
			}
			mu.Lock()
			logged := buf.String()
			mu.Unlock()
			if logged != "" {
				t.Errorf("the report logged:\n%s", logged)
			}
			all.WriteString(logged)
			if strings.Contains(all.String(), "hunter2") || strings.Contains(all.String(), "4321") {
				t.Errorf("the secret value leaked:\n%s", all.String())
			}
			doc, _ := cfgJSON(t, root, "config", "list", "--json")
			pin := cfgRow(t, doc, "pin", "cfg-pin")
			if pin["value"] != tc.pin || pin["layer"] != tc.layer || pin["secret"] != true || pin["default"] != float64(0) {
				t.Errorf("pin = %v, want value %v at layer %s with the zero default visible", pin, tc.pin, tc.layer)
			}
			if ttl := cfgRow(t, doc, "ttl", "cfg-pin"); ttl["value"] != "****" || ttl["default"] != "****" || ttl["layer"] != "default" {
				t.Errorf("ttl = %v, want a nonzero secret default redacted in both fields", ttl)
			}
			out, err := cfgDispatch(root, "config", "get", "pin")
			if err != nil {
				t.Fatal(err)
			}
			if got, _ := cfgField(out, "Value"); got != fmt.Sprint(tc.pin) {
				t.Errorf("get pin Value = %q, want %v:\n%s", got, tc.pin, out)
			}
		})
	}
}

// TestConfigCommandParameterTextCells checks that a tab or newline in a plain
// parameter's value, description or command path stays inside one quoted cell
// of the list table and one line of the get report, and is raw in JSON.
//
// yass: settings@ConfigCommand::RETURN[20]#46bba64f
// yass: settings@ConfigCommand::RETURN[1]#5657a40f
// yass: settings@ConfigCommand::RETURN[2]#b87354bc
func TestConfigCommandParameterTextCells(t *testing.T) {
	t.Setenv("MYAPP_NOTE", "a\tb\nc")
	root, _ := cfgBuild(t, cfgBaseOpts(t), cfgRunCtl)

	for _, cmd := range [][]string{{"config"}, {"config", "list"}} {
		out, err := cfgDispatch(root, cmd...)
		if err != nil {
			t.Fatal(err)
		}
		wantRows := []string{
			`KEY   VALUE      FROM  ENV         COMMAND     DESCRIPTION`,
			`note  "a\tb\nc"  env   MYAPP_NOTE  "cfg\tctl"  "free\ttext\nhere"`,
		}
		if rows := cfgTableRows(t, out); !reflect.DeepEqual(rows, wantRows) {
			t.Errorf("%v table:\n%s\nwant:\n%s", cmd, strings.Join(rows, "\n"), strings.Join(wantRows, "\n"))
		}
		if strings.Contains(out, "\t") {
			t.Errorf("%v wrote a raw tab:\n%q", cmd, out)
		}
	}

	out, err := cfgDispatch(root, "config", "get", "note")
	if err != nil {
		t.Fatal(err)
	}
	for label, want := range map[string]string{
		"Key": "note", "Command": `"cfg\tctl"`, "Description": `"free\ttext\nhere"`,
		"Default": `""`, "Value": `"a\tb\nc"`, "From": "env",
	} {
		if got, ok := cfgField(out, label); !ok || got != want {
			t.Errorf("get note: %s = %q (present %v), want %q:\n%s", label, got, ok, want, out)
		}
	}
	if n := strings.Count(out, "\n"); n != 14 || strings.Contains(out, "\t") {
		t.Errorf("get note wrote %d lines, want 14 and no raw tab:\n%q", n, out)
	}

	for _, args := range [][]string{{"config", "list", "--json"}, {"config", "get", "note", "--json"}} {
		doc, _ := cfgJSON(t, root, args...)
		p := cfgOne(t, doc)
		if p["value"] != "a\tb\nc" || p["description"] != "free\ttext\nhere" || p["command"] != "cfg\tctl" {
			t.Errorf("%v: JSON is not raw: %v", args, p)
		}
	}
}

// TestConfigCommandGetParameterAfterFailedLoad checks config get for a plain
// parameter after the settings load failed: by flag name and by source key it
// still answers, with the load error alongside, and a key that names nothing
// still fails.
//
// yass: settings@ConfigCommand::ERROR[4]#1ea2f98e
// yass: settings@ConfigCommand::RETURN[9]#11d7ebd4
// yass: settings@ConfigCommand::INPUT[8]#94b1d57f
// yass: settings@ConfigCommand::INVARIANT[2]#cd7c67b8
func TestConfigCommandGetParameterAfterFailedLoad(t *testing.T) {
	cfgUnsetenv(t, "OTHER_PORT")
	reg := NewSettings()
	DefineSetting(reg, "count", SettingSpec[int]{Desc: "a count"})
	t.Setenv("OTHER_COUNT", "many")
	o := []Option{WithName("other"), WithConfigPaths(t.TempDir()), WithSettings(reg), WithConfigCommand("")}
	root, _ := cfgBuild(t, o, cfgRunServe)
	if reg.Err() == nil {
		t.Fatal("the load did not fail")
	}
	cfgGot.ran = ""
	if _, err := cfgDispatch(root, "serve"); err == nil || cfgGot.ran != "" {
		t.Fatalf("serve: err %v, ran %q; want the deferred load error", err, cfgGot.ran)
	}

	var texts []string
	for _, key := range []string{"port", "other.port"} {
		out, err := cfgDispatch(root, "config", "get", key)
		if err != nil {
			t.Fatalf("get %s: %v", key, err)
		}
		if !strings.Contains(out, "Load error: venom: setting \"count\" from env") {
			t.Errorf("get %s does not report the load error:\n%s", key, out)
		}
		for label, want := range map[string]string{
			"Key": "port", "Command": "serve", "Env": "OTHER_PORT", "Source key": "other.port", "Value": "8080", "From": "default",
		} {
			if got, _ := cfgField(out, label); got != want {
				t.Errorf("get %s: %s = %q, want %q:\n%s", key, label, got, want, out)
			}
		}
		texts = append(texts, out)
	}
	if texts[0] != texts[1] {
		t.Errorf("get by flag name and by source key differ after the failed load")
	}
	doc, _ := cfgJSON(t, root, "config", "get", "port", "--json")
	if p := cfgOne(t, doc); doc.LoadError == nil || !strings.Contains(*doc.LoadError, "many") || p["key"] != "port" || p["value"] != float64(8080) {
		t.Errorf("get port --json: load error %v, parameter %v", doc.LoadError, p)
	}
	list, _ := cfgJSON(t, root, "config", "list", "--json")
	if list.LoadError == nil || len(list.Parameters) != 1 || len(list.Settings) != 1 {
		t.Errorf("list --json after the failed load = %+v", list)
	}

	for _, key := range []string{"unknown", "myapp.port", "other.unknown", "PORT", ""} {
		out, err := cfgDispatch(root, "config", "get", key)
		if !errors.Is(err, ErrUnknownSetting) || out != "" {
			t.Errorf("get %q: %v, output %q; want ErrUnknownSetting and no report", key, err, out)
		}
		if err != nil && !strings.Contains(err.Error(), strconv.Quote(key)) {
			t.Errorf("get %q: error %q does not name the key", key, err)
		}
	}
}

// TestConfigCommandParameterOrder checks the listing order on the decoded
// parameters array itself: by key, then by command, whatever order the
// functions were passed in; that a registered function that was not passed
// gives no row; and that get on a flag three commands share writes all three
// of those rows, ordered by command, as text blocks and as a JSON array,
// whichever order the functions were passed in.
//
// yass: settings@ConfigCommand::RETURN[19]#6a0e359d
// yass: settings@ConfigCommand::RETURN[10]#27445afb
// yass: settings@ConfigCommand::RETURN[1]#5657a40f
// yass: settings@ConfigCommand::RETURN[2]#b87354bc
// yass: settings@ConfigCommand::INPUT[8]#94b1d57f
func TestConfigCommandParameterOrder(t *testing.T) {
	cfgUnsetenv(t, "MYAPP_PORT", "MYAPP_REGION", "MYAPP_TIMEOUT", "MYAPP_REPLICAS", "MYAPP_COUNT", "MYAPP_RETRIES", "MYAPP_HOST", "MYAPP_TAGS")
	want := [][2]string{
		{"count", "cfg-serve"}, {"host", "cfg-bound"},
		{"port", "cfg admin"}, {"port", "cfg-bound"}, {"port", "cfg-serve"},
		{"region", "cfg-serve"}, {"replicas", "cfg-serve"}, {"retries", "cfg-serve"},
		{"tags", "cfg-bound"}, {"timeout", "cfg-serve"},
	}
	for _, fns := range [][]any{
		{cfgParamServe, cfgParamBound, cfgParamAdmin},
		{cfgParamAdmin, cfgParamServe, cfgParamBound},
		{cfgParamBound, cfgParamAdmin, cfgParamServe},
	} {
		root, _ := cfgBuild(t, cfgBaseOpts(t), fns...)
		doc, js := cfgJSON(t, root, "config", "list", "--json")
		var got [][2]string
		for _, p := range doc.Parameters {
			got = append(got, [2]string{p["key"].(string), p["command"].(string)})
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("parameters in order = %v\nwant %v", got, want)
		}
		if params := cfgParams(t, js); strings.Contains(params, "token") || strings.Contains(params, "cfg-secret") {
			t.Errorf("a registered function that was not passed is listed:\n%s", js)
		}

		// The text table keeps the same order.
		out, err := cfgDispatch(root, "config", "list")
		if err != nil {
			t.Fatal(err)
		}
		var rows [][2]string
		for _, row := range cfgTableRows(t, out)[1:] {
			f := strings.Fields(row)
			command := f[4]
			if command == "cfg" {
				command = "cfg admin"
			}
			rows = append(rows, [2]string{f[0], command})
		}
		// A []string row's value cell holds a space-free [] here, and count,
		// region and retries have one-word values, so the fields line up.
		if !reflect.DeepEqual(rows, want) {
			t.Errorf("table rows in order = %v\nwant %v", rows, want)
		}

		// get reports the port of every command that declares it, none
		// dropped, in the listing's order.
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
		header, _, _ := strings.Cut(out, "\n\n")
		wantGet := header + "\n\n" +
			block("cfg admin", "admin port", "9090") + "\n" +
			block("cfg-bound", "listen port", "0") + "\n" +
			block("cfg-serve", "listen port", "8080")
		if !strings.HasPrefix(header, "Config file: none found\nSearch paths: ") {
			t.Fatalf("header = %q", header)
		}
		wantJSON := []map[string]any{
			{"command": "cfg admin", "description": "admin port", "default": float64(9090)},
			{"command": "cfg-bound", "description": "listen port", "default": float64(0)},
			{"command": "cfg-serve", "description": "listen port", "default": float64(8080)},
		}
		for _, key := range []string{"port", "myapp.port"} {
			out, err := cfgDispatch(root, "config", "get", key)
			if err != nil {
				t.Fatalf("get %s: %v", key, err)
			}
			if out != wantGet {
				t.Errorf("get %s:\n%s\nwant:\n%s", key, out, wantGet)
			}

			doc, js := cfgJSON(t, root, "config", "get", key, "--json")
			raw := cfgRawDoc(t, js)
			for _, member := range []string{"setting", "settings", "parameter"} {
				if _, has := raw[member]; has {
					t.Errorf("get %s --json carries %s:\n%s", key, member, js)
				}
			}
			if len(doc.Parameters) != len(wantJSON) {
				t.Fatalf("get %s --json holds %d parameter objects, want one for each of the %d commands:\n%s", key, len(doc.Parameters), len(wantJSON), js)
			}
			for i, want := range wantJSON {
				p := doc.Parameters[i]
				if p["key"] != "port" || p["value"] != want["default"] || p["layer"] != "default" {
					t.Errorf("get %s --json parameters[%d] = %v", key, i, p)
				}
				for member, value := range want {
					if p[member] != value {
						t.Errorf("get %s --json parameters[%d]: %s = %v, want %v", key, i, member, p[member], value)
					}
				}
			}
		}
	}
}

// TestConfigCommandParameterJSONMemberOrder checks the text of a parameter
// object as written, which a decoded map cannot show: its members come in the
// order ConfigJSONOutput lists them, command right after key, in the list and
// in get alike, and the whole indented object is byte for byte the one
// expected.
//
// yass: settings@ConfigCommand::RETURN[2]#b87354bc
// yass: settings@ConfigCommand::RETURN[14]#0a46ee81
func TestConfigCommandParameterJSONMemberOrder(t *testing.T) {
	cfgUnsetenv(t, "MYAPP_PORT")
	root, _ := cfgBuild(t, cfgBaseOpts(t), cfgRunServe)
	const object = `    {
      "key": "port",
      "command": "serve",
      "env": "MYAPP_PORT",
      "config_key": "port",
      "source_key": "myapp.port",
      "type": "int",
      "description": "listen port",
      "default": 8080,
      "value": 8080,
      "layer": "default",
      "secret": false
    }`
	wantOrder := []string{"key", "command", "env", "config_key", "source_key", "type", "description", "default", "value", "layer", "secret"}
	for _, args := range [][]string{{"config", "--json"}, {"config", "list", "--json"}, {"config", "get", "port", "--json"}, {"config", "get", "myapp.port", "--json"}} {
		_, js := cfgJSON(t, root, args...)
		if !strings.Contains(js, "\n  \"parameters\": [\n"+object+"\n  ]\n}\n") {
			t.Errorf("%v does not write the parameter object in the listed member order:\n%s", args, js)
		}
		// The same order, read token by token from the parameters member.
		dec := json.NewDecoder(strings.NewReader(cfgParams(t, js)))
		var got []string
		for depth := 0; ; {
			tok, err := dec.Token()
			if err != nil {
				break
			}
			switch tok {
			case json.Delim('['), json.Delim('{'):
				depth++
				continue
			case json.Delim(']'), json.Delim('}'):
				depth--
				continue
			}
			if depth == 2 { // a member name of the one parameter object
				got = append(got, tok.(string))
				if _, err := dec.Token(); err != nil { // its scalar value
					t.Fatalf("%v: %v", args, err)
				}
			}
		}
		if !reflect.DeepEqual(got, wantOrder) {
			t.Errorf("%v: parameter object members in order = %v, want %v", args, got, wantOrder)
		}
	}
}

// TestConfigCommandGetLookupKeyBeforeSourceKey checks the Lookup calls of
// config get when KEY is one parameter's flag name and another's source key:
// KEY names the first only, so the second, though its source key equals KEY,
// is never looked up.
//
// yass: settings@ConfigCommand::SIDE-EFFECT[6]#d49d8f75
// yass: settings@ConfigCommand::INPUT[8]#94b1d57f
func TestConfigCommandGetLookupKeyBeforeSourceKey(t *testing.T) {
	cfgUnsetenv(t, "MYAPP_PORT", "MYAPP_SVC.PORT")
	// Under source prefix svc, alpha's port has source key svc.port, which is
	// also the flag name of dotted's parameter, whose source key is
	// svc.svc.port.
	src := newRecSource(map[string]any{"svc.port": 11, "svc.svc.port": 22})
	root, _ := cfgBuild(t, cfgBaseOpts(t, WithSource(src), WithSourcePrefix("svc")), output46Alpha, output46Dotted)
	for _, tc := range []struct {
		key     string
		lookups []string
		command string
		value   float64
	}{
		{"svc.port", []string{"svc.svc.port"}, "dotted", 22},
		{"svc.svc.port", []string{"svc.svc.port"}, "dotted", 22},
		{"port", []string{"svc.port"}, "alpha", 11},
	} {
		for _, args := range [][]string{{"config", "get", tc.key}, {"config", "get", tc.key, "--json"}} {
			src.reset()
			out, err := cfgDispatch(root, args...)
			if err != nil {
				t.Fatalf("%v: %v", args, err)
			}
			if got := src.looked(); !reflect.DeepEqual(got, tc.lookups) {
				t.Errorf("%v: Lookup called with %v, want %v", args, got, tc.lookups)
			}
			if args[len(args)-1] == "--json" {
				if p := cfgOne(t, cfgDecode(t, out)); p["command"] != tc.command || p["value"] != tc.value || p["layer"] != "source" {
					t.Errorf("%v: parameter = %v, want %v of %s from source", args, p, tc.value, tc.command)
				}
			}
		}
	}
}

// TestConfigCommandDefaultRegistry checks that an App without WithSettings
// reports the package default registry, with names derived under that App,
// and that WithSettings replaces it.
//
// yass: settings@ConfigCommand::RETURN[4]#1194eaba
// yass: settings@ConfigCommand::RETURN[6]#ef2e7c93
// yass: settings@AppSettings::INPUT[1]#8c67b27a
func TestConfigCommandDefaultRegistry(t *testing.T) {
	const key = "venomtest.default-registry" // testDefaultSetting, declared on the default registry
	cfgUnsetenv(t, "VCFG_VENOMTEST_DEFAULT_REGISTRY", "VCFG_PORT")
	o := []Option{WithName("vcfg"), WithConfigPaths(t.TempDir()), WithConfigCommand("")}
	root, _ := cfgBuild(t, o, cfgRunServe)
	doc, js := cfgJSON(t, root, "config", "list", "--json")
	var found map[string]any
	for _, s := range doc.Settings {
		if s["key"] == key {
			found = s
		}
	}
	if found == nil {
		t.Fatalf("the default registry's setting is not listed:\n%s", js)
	}
	if found["env"] != "VCFG_VENOMTEST_DEFAULT_REGISTRY" || found["source_key"] != "vcfg."+key || found["default"] != float64(1) {
		t.Errorf("setting = %v, want names derived under the App", found)
	}
	if p := cfgRow(t, doc, "port", "serve"); p["env"] != "VCFG_PORT" || p["source_key"] != "vcfg.port" {
		t.Errorf("port = %v", p)
	}
	for _, k := range []string{key, "vcfg." + key} {
		out, err := cfgDispatch(root, "config", "get", k)
		if err != nil {
			t.Fatalf("get %s: %v", k, err)
		}
		if got, _ := cfgField(out, "Key"); got != key {
			t.Errorf("get %s: Key = %q", k, got)
		}
	}
	if out, err := cfgDispatch(root, "config", "check", key, "5"); err != nil || out != key+": value accepted\n" {
		t.Errorf("check on the default registry: %q, %v", out, err)
	}
	if out, err := cfgDispatch(root, "config", "check", key, "five"); err == nil || out != "" {
		t.Errorf("check of a bad value on the default registry: %q, %v", out, err)
	}

	// WithSettings selects another registry, so the default one's settings
	// are gone from the report.
	root, _ = cfgBuild(t, append(o, WithSettings(NewSettings())), cfgRunServe)
	doc, js = cfgJSON(t, root, "config", "list", "--json")
	if len(doc.Settings) != 0 || strings.Contains(js, key) {
		t.Errorf("WithSettings still reports the default registry:\n%s", js)
	}
	if _, err := cfgDispatch(root, "config", "get", key); !errors.Is(err, ErrUnknownSetting) {
		t.Errorf("get %s under WithSettings: %v, want ErrUnknownSetting", key, err)
	}
}
