package venom

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
// parameters: the resolution steps and their parity with dispatch under
// WithEnvPrefix and WithViper, a Build tree that is dispatched more than
// once, Lookup call sites and redaction. The shape of both output forms and
// the layers one at a time are checked in config_parameter_output_test.go and
// config_parameter_resolution_test.go; only what those leave open is here.

func cfgParamServe(ctx context.Context, port int, region string, timeout time.Duration, replicas int, count int, retries int) error {
	return nil
}
func cfgParamAdmin(ctx context.Context, port int) error { return nil }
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
	ran     string
	port    int
	timeout time.Duration
	token   string
	public  string
	pin     int
	types   cfgTypesArgs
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

func cfgRunPin(ctx context.Context, pin int, ttl time.Duration) error { return nil }
func cfgRunHyphen(ctx context.Context, maxConns int) error {
	cfgGot.ran, cfgGot.port = "cfg-hyphen", maxConns
	return nil
}

func cfgRunTimed(ctx context.Context, port int, timeout time.Duration) error {
	cfgGot.ran, cfgGot.port, cfgGot.timeout = "cfg-timed", port, timeout
	return nil
}

func cfgRunStatus(ctx context.Context) error {
	cfgGot.ran = "status"
	return nil
}

func cfgRunVault(ctx context.Context, token string, pin int) error {
	cfgGot.ran, cfgGot.token, cfgGot.pin = "cfg-vault", token, pin
	return nil
}

func cfgRunWeird(ctx context.Context, weird string) error { return nil }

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
	// A command whose two flags keep their defaults unless given, and a
	// command with no flag at all: an embedder's status command.
	Register(&FuncMeta{
		FullName:    funcName(cfgRunTimed),
		CommandPath: []string{"cfg-timed"},
		Params: []ParamMeta{
			{Name: "port", Type: "int", FlagName: "port", Default: "8080", Desc: "listen port"},
			{Name: "timeout", Type: "time.Duration", FlagName: "timeout", Default: "30s", Desc: "request timeout"},
		},
	})
	Register(&FuncMeta{FullName: funcName(cfgRunStatus), CommandPath: []string{"status"}})
	// @secret parameters with nonempty defaults, whose flags display ****.
	Register(&FuncMeta{
		FullName:    funcName(cfgRunVault),
		CommandPath: []string{"cfg-vault"},
		Params: []ParamMeta{
			{Name: "token", Type: "string", FlagName: "token", Default: "dflt-secret", Desc: "vault token", Secret: true},
			{Name: "pin", Type: "int", FlagName: "pin", Default: "1234", Desc: "vault pin", Secret: true},
		},
	})
	// A supported flag that shares its name with cfg-excl's unsupported one.
	Register(&FuncMeta{
		FullName:    funcName(cfgRunWeird),
		CommandPath: []string{"cfg-weird"},
		Params:      []ParamMeta{{Name: "weird", Type: "string", FlagName: "weird", Desc: "a supported namesake"}},
	})
}

// cfgDispatch dispatches args on an already built root and returns standard
// output and the error. The caller reuses the root across calls on purpose,
// and nothing is reset between them: the config command clears its own --json
// flag once it has run, so each call chooses its form by its arguments alone.
func cfgDispatch(root *cobra.Command, args ...string) (string, error) {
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

// cfgViperState is what an embedder reads from the App's viper instance: its
// keys, and its settings, which hold the value every bound flag supplies.
type cfgViperState struct {
	keys     []string
	settings map[string]any
}

func cfgViperSnapshot(v *viper.Viper) cfgViperState {
	keys := v.AllKeys()
	sort.Strings(keys)
	return cfgViperState{keys, v.AllSettings()}
}

// cfgViperUnchanged fails the test when v no longer reads as before did.
func cfgViperUnchanged(t *testing.T, v *viper.Viper, before cfgViperState, after string) {
	t.Helper()
	if got := cfgViperSnapshot(v); !reflect.DeepEqual(got, before) {
		t.Errorf("%s changed the App's viper instance:\n keys     %v -> %v\n settings %#v -> %#v",
			after, before.keys, got.keys, before.settings, got.settings)
	}
}

// TestConfigCommandReusedTreeSecretFlag checks that a secret flag given to
// one command of a reused Build tree reaches no later config report: not the
// row of the command that took it, and not the row of another command that
// shares the flag name without @secret, which no redaction would cover.
// config get reports both commands' rows, so both are checked there too. The
// reports hide the flag without unbinding it: the App's viper instance reads
// after each of them as it read before the first.
//
// yass: settings@ConfigCommand::RETURN[25]#efe9966f
// yass: settings@ConfigCommand::RETURN[16]#80071f2c
// yass: settings@ConfigCommand::RETURN[19]#6a0e359d
// yass: settings@ConfigCommand::SIDE-EFFECT[8]#414f0b18
func TestConfigCommandReusedTreeSecretFlag(t *testing.T) {
	cfgUnsetenv(t, "MYAPP_TOKEN")
	root, v := cfgBuild(t, cfgBaseOpts(t), cfgRunSecret, cfgRunPublic)

	cfgGot.token, cfgGot.public = "", "unset"
	if _, err := cfgDispatch(root, "z-secret", "--token", "s3cr3t"); err != nil || cfgGot.token != "s3cr3t" {
		t.Fatalf("z-secret --token: err %v, token %q; the command must receive its flag", err, cfgGot.token)
	}
	// What the dispatch left in viper, as on a tree with no config command:
	// the flag bound to its key, and so its value.
	before := cfgViperSnapshot(v)
	if !v.IsSet("token") || v.GetString("token") != "s3cr3t" || !reflect.DeepEqual(before.settings, map[string]any{"token": "s3cr3t"}) {
		t.Fatalf("after z-secret --token viper reads %#v, want the flag still bound", before.settings)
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
		// The flag was hidden from the report alone: viper holds the binding
		// and the value it held before.
		cfgViperUnchanged(t, v, before, strings.Join(args, " "))
		outs[strings.Join(args, " ")] = out
	}
	if !v.IsSet("token") || v.GetString("token") != "s3cr3t" {
		t.Errorf("after the reports viper reads token %q, set %v; want the flag bound again", v.GetString("token"), v.IsSet("token"))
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

	// The other command, dispatched without its flag, resolves its own unset
	// value, not the first command's flag: FlagBindingProcedure binds its own
	// flag to the key they share.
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
// shows the layer beneath the flag, and leaves the flag bound in viper.
//
// yass: settings@ConfigCommand::RETURN[25]#efe9966f
// yass: settings@ConfigCommand::RETURN[15]#b21c48b4
// yass: settings@ConfigCommand::SIDE-EFFECT[8]#414f0b18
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
			root, v := cfgBuild(t, cfgBaseOpts(t, tc.opts...), cfgRunServe)
			cfgGot.port = 0
			if _, err := cfgDispatch(root, "serve", "--port", "4444"); err != nil || cfgGot.port != 4444 {
				t.Fatalf("serve --port 4444: err %v, port %d", err, cfgGot.port)
			}
			before := cfgViperSnapshot(v)
			defer func() {
				cfgViperUnchanged(t, v, before, "the reports")
				if v.GetInt("port") != 4444 {
					t.Errorf("after the reports viper reads port %d, want the flag's 4444 still bound", v.GetInt("port"))
				}
			}()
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

// TestConfigCommandParameterLayerPrecedence walks the six resolution steps of
// ConfigParameterResolution, with the layers beneath the winning one also
// set: under the default upper-case prefix, under a lower-case or mixed-case
// WithEnvPrefix, and under a WithViper extension that sets its own prefix,
// binds its own variable or writes a value. Each row names its step. For
// every row the command, dispatched on the same root after the reports,
// receives the value the report showed, except in the rows marked as limits,
// which pin the cases the design lists where viper's public API cannot tell
// the report what a dispatch resolves. Lookup must be called only when no
// environment variable and no viper value resolves the parameter.
//
// yass: settings@ConfigCommand::RETURN[14]#0a46ee81
// yass: settings@ConfigCommand::RETURN[15]#b21c48b4
// yass: settings@ConfigCommand::SIDE-EFFECT[5]#3722bfe2
// yass: settings@ConfigCommand::SIDE-EFFECT[7]#b47c3210
// yass: settings@Source::INVARIANT[5]#cbe2a846
func TestConfigCommandParameterLayerPrecedence(t *testing.T) {
	type ext = func(*viper.Viper)
	setDefault := ext(func(v *viper.Viper) { v.SetDefault("port", 6000) })
	set := ext(func(v *viper.Viper) { v.Set("port", 9999) })
	// A variable an extension binds itself, which viper reads ahead of the
	// name venom binds at dispatch.
	bindEnv := ext(func(v *viper.Viper) { _ = v.BindEnv("port", "SERVICE_PORT") })
	// A prefix an extension sets on viper: AutomaticEnv then reads OTHER_PORT,
	// while a dispatch still binds MYAPP_PORT.
	otherPrefix := ext(func(v *viper.Viper) { v.SetEnvPrefix("OTHER") })
	const file = "port: 3000\n"
	for _, tc := range []struct {
		name     string
		prefix   string // WithEnvPrefix, when not empty
		env      map[string]string
		config   string
		viper    []ext
		noSource bool // the Source holds no value for the parameter
		want     int
		layer    string
		envName  string
		lookup   bool // whether the report may call Lookup for the parameter
		dispatch int  // what the command receives, in a row that pins a limit
	}{
		// Step 1: viper reports the key set and the AutomaticEnv variable is set.
		{name: "1 automatic env over config file", env: map[string]string{"MYAPP_PORT": "7000"}, config: file,
			want: 7000, layer: "env", envName: "MYAPP_PORT"},
		{name: "1 automatic env over viper default", env: map[string]string{"MYAPP_PORT": "7000"}, viper: []ext{setDefault},
			want: 7000, layer: "env", envName: "MYAPP_PORT"},
		{name: "1 viper Set over automatic env and config file", env: map[string]string{"MYAPP_PORT": "7000"}, config: file, viper: []ext{set},
			want: 9999, layer: "viper", envName: "MYAPP_PORT"},
		{name: "1 automatic env under a lower-case prefix", prefix: "myapp", env: map[string]string{"MYAPP_PORT": "7000"}, config: file,
			want: 7000, layer: "env", envName: "myapp_PORT"},
		{name: "1 automatic env over an extension's BindEnv", env: map[string]string{"MYAPP_PORT": "7000", "SERVICE_PORT": "9000"}, viper: []ext{bindEnv},
			want: 7000, layer: "env", envName: "MYAPP_PORT"},
		{name: "1 automatic env under the prefix an extension set", env: map[string]string{"OTHER_PORT": "9000", "MYAPP_PORT": "7000"}, viper: []ext{otherPrefix},
			want: 9000, layer: "env", envName: "MYAPP_PORT"},

		// Step 2: viper reports the key set, only the bound variable is set
		// and the config file holds the key.
		{name: "2 bound env over config file", prefix: "myapp", env: map[string]string{"myapp_PORT": "7000"}, config: file,
			want: 7000, layer: "env", envName: "myapp_PORT"},
		{name: "2 bound env under a mixed-case prefix", prefix: "MyApp", env: map[string]string{"MyApp_PORT": "7000"}, config: file, viper: []ext{setDefault},
			want: 7000, layer: "env", envName: "MyApp_PORT"},
		{name: "2 bound env over config file when an extension set another prefix", env: map[string]string{"MYAPP_PORT": "7000"}, config: file, viper: []ext{otherPrefix},
			want: 7000, layer: "env", envName: "MYAPP_PORT"},
		{name: "2 limit: a viper Set over a config-file key is hidden behind the bound env", prefix: "myapp", env: map[string]string{"myapp_PORT": "7000"}, config: file, viper: []ext{set},
			want: 7000, layer: "env", envName: "myapp_PORT", dispatch: 9999},
		{name: "2 limit: an extension's BindEnv over a config-file key is hidden behind the bound env", prefix: "myapp", env: map[string]string{"myapp_PORT": "7000", "SERVICE_PORT": "9000"}, config: file, viper: []ext{bindEnv},
			want: 7000, layer: "env", envName: "myapp_PORT", dispatch: 9000},

		// Step 3: viper reports the key set, in every other case.
		{name: "3 config file over viper default and source", config: file, viper: []ext{setDefault},
			want: 3000, layer: "config", envName: "MYAPP_PORT"},
		{name: "3 viper default over source", viper: []ext{setDefault},
			want: 6000, layer: "viper", envName: "MYAPP_PORT"},
		{name: "3 viper Set over source", viper: []ext{set},
			want: 9999, layer: "viper", envName: "MYAPP_PORT"},
		{name: "3 viper Set over a config-file key keeps the Set value", config: file, viper: []ext{set},
			want: 9999, layer: "config", envName: "MYAPP_PORT"},
		{name: "3 viper Set over the bound env", prefix: "myapp", env: map[string]string{"myapp_PORT": "7000"}, viper: []ext{set},
			want: 9999, layer: "viper", envName: "myapp_PORT"},
		{name: "3 an extension's BindEnv over the bound env", prefix: "myapp", env: map[string]string{"myapp_PORT": "7000", "SERVICE_PORT": "9000"}, viper: []ext{bindEnv},
			want: 9000, layer: "viper", envName: "myapp_PORT"},
		{name: "3 an extension's BindEnv alone", env: map[string]string{"SERVICE_PORT": "9000"}, viper: []ext{bindEnv},
			want: 9000, layer: "viper", envName: "MYAPP_PORT"},
		{name: "3 an extension's BindEnv over a config-file key", env: map[string]string{"SERVICE_PORT": "9000"}, config: file, viper: []ext{bindEnv},
			want: 9000, layer: "config", envName: "MYAPP_PORT"},
		{name: "3 limit: a viper default is reported though the bound env outranks it", prefix: "myapp", env: map[string]string{"myapp_PORT": "7000"}, viper: []ext{setDefault},
			want: 6000, layer: "viper", envName: "myapp_PORT", dispatch: 7000},

		// Step 4: viper reports the key unset and the bound variable is set.
		{name: "4 bound env over source", prefix: "myapp", env: map[string]string{"myapp_PORT": "7000"},
			want: 7000, layer: "env", envName: "myapp_PORT"},
		{name: "4 bound env when an extension set another prefix", env: map[string]string{"MYAPP_PORT": "7000"}, viper: []ext{otherPrefix},
			want: 7000, layer: "env", envName: "MYAPP_PORT"},

		// Step 5: the Source.
		{name: "5 source over default", want: 5000, layer: "source", envName: "MYAPP_PORT", lookup: true},
		{name: "5 source under a lower-case prefix", prefix: "myapp", want: 5000, layer: "source", envName: "myapp_PORT", lookup: true},

		// Step 6: the default.
		{name: "6 default when the source lacks the key", noSource: true,
			want: 8080, layer: "default", envName: "MYAPP_PORT", lookup: true},
		// MYAPP_PORT is neither the AutomaticEnv name, OTHER_PORT, nor the
		// bound one, myapp_PORT: no layer reads it, as at dispatch.
		{name: "6 default when only a variable no layer reads is set", prefix: "myapp", env: map[string]string{"MYAPP_PORT": "7000"}, viper: []ext{otherPrefix}, noSource: true,
			want: 8080, layer: "default", envName: "myapp_PORT", lookup: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfgUnsetenv(t, "MYAPP_PORT", "myapp_PORT", "MyApp_PORT", "OTHER_PORT", "SERVICE_PORT")
			for k, val := range tc.env {
				t.Setenv(k, val)
			}
			vals := map[string]any{"myapp.port": json.Number("5000")}
			if tc.noSource {
				vals = nil
			}
			src := newRecSource(vals)
			o := cfgBaseOpts(t, WithSource(src))
			if tc.prefix != "" {
				o = append(o, WithEnvPrefix(tc.prefix))
			}
			if tc.config != "" {
				o = append(o, cfgConfigDir(t, tc.config))
			}
			for _, fn := range tc.viper {
				o = append(o, WithViper(func(v *viper.Viper) error {
					fn(v)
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

			// Parity: the command resolves what the report showed, but for
			// the rows that pin a limit.
			received := tc.want
			if tc.dispatch != 0 {
				received = tc.dispatch
			}
			cfgGot.ran, cfgGot.port = "", 0
			if _, err := cfgDispatch(root, "serve"); err != nil || cfgGot.ran != "serve" {
				t.Fatalf("serve: err %v, ran %q", err, cfgGot.ran)
			}
			if cfgGot.port != received {
				t.Errorf("serve received port %d, want %d; config reported %d from %s", cfgGot.port, received, tc.want, tc.layer)
			}
		})
	}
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

// TestConfigCommandReusedTreePreservesViper checks that dispatching a command
// on a reused Build root leaves viper's flag bindings and defaults intact for
// later dispatches and embedders — both without WithConfigCommand and with it.
//
// yass: settings@ConfigCommand::RETURN[25]#efe9966f
// yass: settings@ConfigCommand::SIDE-EFFECT[8]#414f0b18
// yass: settings@ConfigCommand::SIDE-EFFECT[9]#0f10a58a
func TestConfigCommandReusedTreePreservesViper(t *testing.T) {
	cfgUnsetenv(t, "MYAPP_PORT", "MYAPP_TIMEOUT")

	type timedCfg struct {
		Port    int           `mapstructure:"port"`
		Timeout time.Duration `mapstructure:"timeout"`
	}

	t.Run("without WithConfigCommand", func(t *testing.T) {
		o := []Option{WithName("myapp"), WithConfigPaths(t.TempDir()), WithSettings(NewSettings())}
		root, v := cfgBuild(t, o, cfgRunTimed, cfgRunStatus, cfgRunServe)

		cfgGot.ran, cfgGot.port, cfgGot.timeout = "", 0, 0
		if _, err := cfgDispatch(root, "cfg-timed"); err != nil {
			t.Fatalf("cfg-timed: %v", err)
		}
		if cfgGot.port != 8080 || cfgGot.timeout != 30*time.Second {
			t.Fatalf("cfg-timed got port=%d timeout=%v, want 8080 and 30s", cfgGot.port, cfgGot.timeout)
		}
		before := cfgViperSnapshot(v)

		cfgGot.ran = ""
		if _, err := cfgDispatch(root, "status"); err != nil || cfgGot.ran != "status" {
			t.Fatalf("status: err %v, ran %q", err, cfgGot.ran)
		}
		cfgViperUnchanged(t, v, before, "status after cfg-timed")
		if got := v.GetInt("port"); got != 8080 {
			t.Errorf("v.GetInt(port) = %d, want 8080", got)
		}
		if got := v.GetDuration("timeout"); got != 30*time.Second {
			t.Errorf("v.GetDuration(timeout) = %v, want 30s", got)
		}
		var decoded timedCfg
		if err := v.Unmarshal(&decoded); err != nil {
			t.Fatalf("v.Unmarshal after status failed: %v", err)
		}
		if decoded.Port != 8080 || decoded.Timeout != 30*time.Second {
			t.Errorf("v.Unmarshal = %+v, want {Port:8080 Timeout:30s}", decoded)
		}

		// Also check serve (with unchanged --port 8080) -> status.
		cfgGot.ran, cfgGot.port = "", 0
		if _, err := cfgDispatch(root, "serve"); err != nil || cfgGot.port != 8080 {
			t.Fatalf("serve: err %v, port %d", err, cfgGot.port)
		}
		beforeServe := cfgViperSnapshot(v)
		if _, err := cfgDispatch(root, "status"); err != nil {
			t.Fatalf("status after serve: %v", err)
		}
		cfgViperUnchanged(t, v, beforeServe, "status after serve")
		if got := v.GetInt("port"); got != 8080 {
			t.Errorf("v.GetInt(port) after serve->status = %d, want 8080", got)
		}
		decoded = timedCfg{}
		if err := v.Unmarshal(&decoded); err != nil {
			t.Fatalf("v.Unmarshal after serve->status failed: %v", err)
		}
		if decoded.Port != 8080 || decoded.Timeout != 30*time.Second {
			t.Errorf("v.Unmarshal after serve->status = %+v, want {Port:8080 Timeout:30s}", decoded)
		}
	})

	t.Run("with WithConfigCommand", func(t *testing.T) {
		root, v := cfgBuild(t, cfgBaseOpts(t), cfgRunTimed, cfgRunStatus, cfgRunServe)

		cfgGot.ran, cfgGot.port, cfgGot.timeout = "", 0, 0
		if _, err := cfgDispatch(root, "cfg-timed"); err != nil {
			t.Fatalf("cfg-timed: %v", err)
		}
		before := cfgViperSnapshot(v)

		for _, args := range [][]string{{"config"}, {"config", "list", "--json"}, {"config", "get", "port"}} {
			if _, err := cfgDispatch(root, args...); err != nil {
				t.Fatalf("%v: %v", args, err)
			}
			cfgViperUnchanged(t, v, before, strings.Join(args, " "))
		}
		if got := v.GetInt("port"); got != 8080 {
			t.Errorf("v.GetInt(port) after cfg-timed->config = %d, want 8080", got)
		}
		var decoded timedCfg
		if err := v.Unmarshal(&decoded); err != nil {
			t.Fatalf("v.Unmarshal after cfg-timed->config failed: %v", err)
		}
		if decoded.Port != 8080 || decoded.Timeout != 30*time.Second {
			t.Errorf("v.Unmarshal = %+v, want {Port:8080 Timeout:30s}", decoded)
		}

		// Now pass a changed flag: config reports 8080 / default and restores
		// viper's flag binding on return.
		cfgGot.port = 0
		if _, err := cfgDispatch(root, "serve", "--port", "4444"); err != nil || cfgGot.port != 4444 {
			t.Fatalf("serve --port 4444: err %v, port %d", err, cfgGot.port)
		}
		afterServe := cfgViperSnapshot(v)
		if !v.IsSet("port") || v.GetInt("port") != 4444 {
			t.Fatalf("after serve --port 4444: set=%v port=%d", v.IsSet("port"), v.GetInt("port"))
		}

		doc, out := cfgJSON(t, root, "config", "list", "--json")
		for _, cmd := range []string{"cfg-timed", "serve"} {
			p := cfgRow(t, doc, "port", cmd)
			if p["value"] != float64(8080) || p["layer"] != "default" {
				t.Errorf("port of %s = %v, want 8080 / default:\n%s", cmd, p, out)
			}
		}
		if strings.Contains(cfgParams(t, out), "4444") {
			t.Errorf("config list --json leaked 4444:\n%s", out)
		}
		cfgViperUnchanged(t, v, afterServe, "config list --json after serve --port 4444")
		if !v.IsSet("port") || v.GetInt("port") != 4444 {
			t.Errorf("after config: v.IsSet(port)=%v v.GetInt(port)=%d, want true and 4444", v.IsSet("port"), v.GetInt("port"))
		}
	})
}

// TestConfigCommandViperMutationsNoNil checks that WithViper mutations that
// alter Viper's env lookup (SetEnvPrefix, SetEnvKeyReplacer, AllowEmptyEnv,
// RegisterAlias) never cause parameterValue to read nil from Viper or emit
// JSON null.
//
// yass: settings@ConfigCommand::RETURN[15]#b21c48b4
// yass: settings@ConfigCommand::RETURN[2]#b87354bc
func TestConfigCommandViperMutationsNoNil(t *testing.T) {
	t.Run("SetEnvPrefix without config file", func(t *testing.T) {
		cfgUnsetenv(t, "MYAPP_PORT", "OTHER_PORT")
		t.Setenv("MYAPP_PORT", "7000")
		root, _ := cfgBuild(t, cfgBaseOpts(t, WithViper(func(v *viper.Viper) error {
			v.SetEnvPrefix("OTHER")
			return nil
		})), cfgRunServe)
		doc, js := cfgJSON(t, root, "config", "list", "--json")
		p := cfgOne(t, doc)
		if p["value"] != float64(7000) || p["layer"] != "env" || strings.Contains(cfgParams(t, js), `"value": null`) {
			t.Errorf("port = %v, want 7000 / env:\n%s", p, js)
		}
		out, err := cfgDispatch(root, "config", "get", "port")
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := cfgField(out, "Value"); got != "7000" {
			t.Errorf("get port Value = %q, want 7000", got)
		}
		if got, _ := cfgField(out, "From"); got != "env" {
			t.Errorf("get port From = %q, want env", got)
		}
	})

	t.Run("SetEnvPrefix with config file", func(t *testing.T) {
		cfgUnsetenv(t, "MYAPP_PORT", "OTHER_PORT")
		t.Setenv("MYAPP_PORT", "7000")
		root, _ := cfgBuild(t, cfgBaseOpts(t, cfgConfigDir(t, "port: 5000\n"), WithViper(func(v *viper.Viper) error {
			v.SetEnvPrefix("OTHER")
			return nil
		})), cfgRunServe)
		doc, js := cfgJSON(t, root, "config", "list", "--json")
		p := cfgOne(t, doc)
		if p["value"] != float64(7000) || p["layer"] != "env" || strings.Contains(cfgParams(t, js), `"value": null`) {
			t.Errorf("port = %v, want 7000 / env:\n%s", p, js)
		}
		cfgGot.port = 0
		if _, err := cfgDispatch(root, "serve"); err != nil || cfgGot.port != 7000 {
			t.Errorf("serve: err %v, port %d, want 7000", err, cfgGot.port)
		}
	})

	t.Run("SetEnvKeyReplacer", func(t *testing.T) {
		cfgUnsetenv(t, "MYAPP_MAX_CONNS")
		t.Setenv("MYAPP_MAX_CONNS", "12")
		root, _ := cfgBuild(t, cfgBaseOpts(t, WithViper(func(v *viper.Viper) error {
			v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
			return nil
		})), cfgRunHyphen)
		doc, js := cfgJSON(t, root, "config", "list", "--json")
		p := cfgOne(t, doc)
		if p["value"] != float64(12) || p["layer"] != "env" || strings.Contains(cfgParams(t, js), `"value": null`) {
			t.Errorf("max-conns = %v, want 12 / env (never null):\n%s", p, js)
		}
		out, err := cfgDispatch(root, "config", "get", "max-conns")
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := cfgField(out, "Value"); got != "12" {
			t.Errorf("get max-conns Value = %q, want 12", got)
		}
	})

	t.Run("WithAllowEmptyEnv overridden by v.AllowEmptyEnv(false)", func(t *testing.T) {
		cfgUnsetenv(t, "MYAPP_PORT")
		t.Setenv("MYAPP_PORT", "")
		root, _ := cfgBuild(t, cfgBaseOpts(t, WithAllowEmptyEnv(true), WithViper(func(v *viper.Viper) error {
			v.AllowEmptyEnv(false)
			return nil
		})), cfgRunServe)
		doc, js := cfgJSON(t, root, "config", "list", "--json")
		p := cfgOne(t, doc)
		if p["value"] == nil || p["value"] != float64(0) || p["layer"] != "env" || strings.Contains(cfgParams(t, js), `"value": null`) {
			t.Errorf("port = %v, want 0 / env (never null):\n%s", p, js)
		}
	})

	t.Run("RegisterAlias", func(t *testing.T) {
		cfgUnsetenv(t, "MYAPP_PORT", "MYAPP_SERVER_PORT")
		t.Setenv("MYAPP_PORT", "7000")
		root, _ := cfgBuild(t, cfgBaseOpts(t, WithViper(func(v *viper.Viper) error {
			v.RegisterAlias("port", "server-port")
			return nil
		})), cfgRunServe)
		doc, js := cfgJSON(t, root, "config", "list", "--json")
		p := cfgOne(t, doc)
		if p["value"] == nil || p["value"] != float64(7000) || p["layer"] != "env" || strings.Contains(cfgParams(t, js), `"value": null`) {
			t.Errorf("port = %v, want 7000 / env (never null):\n%s", p, js)
		}
	})
}

// TestConfigCommandHookBypassNoFlagLeak checks that setting PersistentPreRunE
// or PersistentPreRun on ConfigCommand(root) — which causes cobra to skip
// root.PersistentPreRunE for config and its subcommands — still masks flags
// from earlier dispatches so no secret or flag value leaks into the report.
//
// yass: settings@ConfigCommand::RETURN[26]#514f7f8d
// yass: settings@ConfigCommand::SIDE-EFFECT[8]#414f0b18
func TestConfigCommandHookBypassNoFlagLeak(t *testing.T) {
	cfgUnsetenv(t, "MYAPP_TOKEN")

	for _, tc := range []struct {
		name string
		hook func(c *cobra.Command, ran *int)
	}{
		{"PersistentPreRunE", func(c *cobra.Command, ran *int) {
			c.PersistentPreRunE = func(*cobra.Command, []string) error {
				*ran++
				return nil
			}
		}},
		{"PersistentPreRun", func(c *cobra.Command, ran *int) {
			c.PersistentPreRun = func(*cobra.Command, []string) {
				*ran++
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hookRuns := 0
			root, v := cfgBuild(t, cfgBaseOpts(t, WithCobra(func(root *cobra.Command) error {
				tc.hook(ConfigCommand(root), &hookRuns)
				return nil
			})), cfgRunSecret, cfgRunPublic)

			cfgGot.token = ""
			if _, err := cfgDispatch(root, "z-secret", "--token", "s3cr3t"); err != nil || cfgGot.token != "s3cr3t" {
				t.Fatalf("z-secret --token: err %v, token %q", err, cfgGot.token)
			}
			before := cfgViperSnapshot(v)

			for _, args := range [][]string{
				{"config"}, {"config", "list"}, {"config", "list", "--json"},
				{"config", "get", "token"}, {"config", "get", "token", "--json"},
			} {
				prevRuns := hookRuns
				out, err := cfgDispatch(root, args...)
				if err != nil {
					t.Fatalf("%v: %v", args, err)
				}
				if hookRuns != prevRuns+1 {
					t.Errorf("%v: config %s ran %d times, want +1", args, tc.name, hookRuns-prevRuns)
				}
				if strings.Contains(out, "s3cr3t") {
					t.Errorf("%v leaked s3cr3t:\n%s", args, out)
				}
				report := cfgReport(t, args, out)
				if strings.Contains(report, "flag") {
					t.Errorf("%v reported flag layer:\n%s", args, out)
				}
				if strings.Contains(report, redactionMarker) {
					t.Errorf("%v reported redaction marker for unset default:\n%s", args, out)
				}
				cfgViperUnchanged(t, v, before, strings.Join(args, " "))
			}

			doc, _ := cfgJSON(t, root, "config", "list", "--json")
			for _, cmd := range []string{"a-public", "z-secret"} {
				p := cfgRow(t, doc, "token", cmd)
				if p["value"] != "" || p["layer"] != "default" {
					t.Errorf("token of %s = %v, want empty string / default", cmd, p)
				}
			}
			if v.GetString("token") != "s3cr3t" {
				t.Errorf("after config reports, v.GetString(token) = %q, want s3cr3t restored", v.GetString("token"))
			}
		})
	}
}

// TestConfigCommandMultiHopSecretDefaultAndJSONReset checks three reused-tree
// invariants:
//  1. Cumulative multi-hop dispatches (serve --port 4444 -> status -> config)
//     still mask earlier changed flags.
//  2. @secret parameters with non-empty defaults keep their real defaults on
//     pristine masking flags (never "****") and restore viper afterwards.
//  3. Local --json flags on config and its subcommands reset after each run so
//     --json followed by a plain invocation outputs text.
//
// yass: settings@ConfigCommand::RETURN[25]#efe9966f
// yass: settings@ConfigCommand::RETURN[16]#80071f2c
// yass: settings@ConfigCommand::RETURN[1]#5657a40f
// yass: settings@ConfigCommand::RETURN[2]#b87354bc
// yass: settings@ConfigCommand::SIDE-EFFECT[8]#414f0b18
func TestConfigCommandMultiHopSecretDefaultAndJSONReset(t *testing.T) {
	t.Run("cumulative multi-hop", func(t *testing.T) {
		cfgUnsetenv(t, "MYAPP_PORT", "MYAPP_MAX_CONNS")
		root, v := cfgBuild(t, cfgBaseOpts(t), cfgRunServe, cfgRunHyphen, cfgRunStatus)

		if _, err := cfgDispatch(root, "serve", "--port", "4444"); err != nil || cfgGot.port != 4444 {
			t.Fatalf("serve --port 4444: err %v, port %d", err, cfgGot.port)
		}
		if _, err := cfgDispatch(root, "cfg-hyphen", "--max-conns", "99"); err != nil || cfgGot.port != 99 {
			t.Fatalf("cfg-hyphen --max-conns 99: err %v, got %d", err, cfgGot.port)
		}
		if _, err := cfgDispatch(root, "status"); err != nil || cfgGot.ran != "status" {
			t.Fatalf("status: err %v, ran %q", err, cfgGot.ran)
		}
		before := cfgViperSnapshot(v)

		doc, out := cfgJSON(t, root, "config", "--json")
		if p := cfgRow(t, doc, "port", "serve"); p["value"] != float64(8080) || p["layer"] != "default" {
			t.Errorf("port after serve->cfg-hyphen->status->config = %v, want 8080 / default", p)
		}
		if p := cfgRow(t, doc, "max-conns", "cfg-hyphen"); p["value"] != float64(10) || p["layer"] != "default" {
			t.Errorf("max-conns after serve->cfg-hyphen->status->config = %v, want 10 / default", p)
		}
		if strings.Contains(cfgParams(t, out), "4444") || strings.Contains(cfgParams(t, out), "99") {
			t.Errorf("config --json leaked an earlier flag:\n%s", out)
		}
		cfgViperUnchanged(t, v, before, "config --json after multi-hop")
		if v.GetInt("port") != 4444 || v.GetInt("max-conns") != 99 {
			t.Errorf("viper bindings not restored: port=%d max-conns=%d", v.GetInt("port"), v.GetInt("max-conns"))
		}
	})

	t.Run("secret non-empty defaults preserved on viper", func(t *testing.T) {
		cfgUnsetenv(t, "MYAPP_TOKEN", "MYAPP_PIN")

		// Verify pristineFlag preserves real default values even though DefValue
		// is redacted to "****" for @secret parameters.
		tokenParam := ParamMeta{Name: "token", Type: "string", FlagName: "token", Default: "dflt-secret", Secret: true}
		pinParam := ParamMeta{Name: "pin", Type: "int", FlagName: "pin", Default: "1234", Secret: true}
		pfToken := pristineFlag(tokenParam)
		pfPin := pristineFlag(pinParam)
		if pfToken.DefValue != redactionMarker || pfPin.DefValue != redactionMarker {
			t.Fatalf("expected redacted DefValue on @secret flags, got %q and %q", pfToken.DefValue, pfPin.DefValue)
		}
		if pfToken.Value.String() != "dflt-secret" || pfPin.Value.String() != "1234" {
			t.Errorf("pristineFlag values = %q, %q; want real defaults dflt-secret and 1234 (never %q)",
				pfToken.Value.String(), pfPin.Value.String(), redactionMarker)
		}

		// Verify masking on viper exposes real defaults while masked, never "****",
		// and restores changed flags afterwards.
		root, v := cfgBuild(t, cfgBaseOpts(t), cfgRunVault, cfgRunPublic)

		// First dispatch without flags: defaults stay real on v across config.
		if _, err := cfgDispatch(root, "cfg-vault"); err != nil || cfgGot.token != "dflt-secret" || cfgGot.pin != 1234 {
			t.Fatalf("cfg-vault default dispatch: err %v, token %q, pin %d", err, cfgGot.token, cfgGot.pin)
		}
		if v.GetString("token") != "dflt-secret" || v.GetInt("pin") != 1234 {
			t.Fatalf("before config: v token=%q pin=%d, want dflt-secret and 1234", v.GetString("token"), v.GetInt("pin"))
		}
		if _, err := cfgDispatch(root, "config"); err != nil {
			t.Fatal(err)
		}
		if v.GetString("token") != "dflt-secret" || v.GetInt("pin") != 1234 {
			t.Errorf("after config: v token=%q pin=%d, want dflt-secret and 1234", v.GetString("token"), v.GetInt("pin"))
		}

		// Now dispatch with explicit flag values, then run config.
		if _, err := cfgDispatch(root, "cfg-vault", "--token", "override-secret", "--pin", "9999"); err != nil || cfgGot.token != "override-secret" || cfgGot.pin != 9999 {
			t.Fatalf("cfg-vault override: err %v, token %q, pin %d", err, cfgGot.token, cfgGot.pin)
		}
		before := cfgViperSnapshot(v)

		// Check maskChanged directly on a temporary flagBindings holding the
		// changed vault flags: while masked, v.Get reads real defaults, never "****".
		vaultCmd, _, err := root.Find([]string{"cfg-vault"})
		if err != nil {
			t.Fatal(err)
		}
		fb := &flagBindings{}
		fb.record("token", vaultCmd.Flags().Lookup("token"), tokenParam)
		fb.record("pin", vaultCmd.Flags().Lookup("pin"), pinParam)
		restore := fb.maskChanged(v)
		if v.IsSet("token") || v.IsSet("pin") {
			t.Errorf("while masked, IsSet(token)=%v IsSet(pin)=%v, want false", v.IsSet("token"), v.IsSet("pin"))
		}
		if v.GetString("token") != "dflt-secret" || v.GetInt("pin") != 1234 {
			t.Errorf("while masked, v token=%q pin=%d, want real defaults dflt-secret and 1234 (never ****)",
				v.GetString("token"), v.GetInt("pin"))
		}
		restore()
		cfgViperUnchanged(t, v, before, "maskChanged + restore")

		// Full config dispatch: neither override nor real secret default leaks;
		// a-public sees empty string / default, cfg-vault sees **** / default.
		for _, args := range [][]string{
			{"config"}, {"config", "list", "--json"},
			{"config", "get", "token"}, {"config", "get", "pin", "--json"},
		} {
			out, err := cfgDispatch(root, args...)
			if err != nil {
				t.Fatalf("%v: %v", args, err)
			}
			body := cfgReport(t, args, out)
			for _, secret := range []string{"override-secret", "9999", "dflt-secret", "1234"} {
				if strings.Contains(body, secret) {
					t.Errorf("%v leaked %q:\n%s", args, secret, out)
				}
			}
			cfgViperUnchanged(t, v, before, strings.Join(args, " "))
		}
		doc, _ := cfgJSON(t, root, "config", "list", "--json")
		if p := cfgRow(t, doc, "token", "a-public"); p["value"] != "" || p["layer"] != "default" {
			t.Errorf("a-public token = %v, want empty / default", p)
		}
		if p := cfgRow(t, doc, "token", "cfg-vault"); p["value"] != redactionMarker || p["default"] != redactionMarker || p["layer"] != "default" {
			t.Errorf("cfg-vault token = %v, want **** / default", p)
		}
		if p := cfgRow(t, doc, "pin", "cfg-vault"); p["value"] != redactionMarker || p["default"] != redactionMarker || p["layer"] != "default" {
			t.Errorf("cfg-vault pin = %v, want **** / default", p)
		}
		if v.GetString("token") != "override-secret" || v.GetInt("pin") != 9999 {
			t.Errorf("after config: v token=%q pin=%d, want override-secret and 9999 restored", v.GetString("token"), v.GetInt("pin"))
		}
	})

	t.Run("extension-added flag on unsupported type masked without leaking", func(t *testing.T) {
		cfgUnsetenv(t, "MYAPP_WEIRD", "MYAPP_NORMAL", "MYAPP_BATCH")
		root, _ := cfgBuild(t, cfgBaseOpts(t, WithCobra(func(root *cobra.Command) error {
			cmd, _, err := root.Find([]string{"cfg-excl"})
			if err != nil {
				return err
			}
			cmd.Flags().String("weird", "", "added by extension")
			return nil
		})), cfgParamExcl, cfgRunWeird)

		// Exercise pristineFlag fallback for a parameter whose Type has no registerFlag entry.
		pf := pristineFlag(ParamMeta{Name: "weird", Type: "chan int", FlagName: "weird"})
		if pf == nil || pf.Changed || pf.Value.String() != "" {
			t.Errorf("pristineFlag fallback = %#v, want non-nil unchanged empty flag", pf)
		}
		// Dispatching cfg-excl with the extension-added flag must not leak onto cfg-weird.
		_, _ = cfgDispatch(root, "cfg-excl", "--weird", "leaked")
		doc, out := cfgJSON(t, root, "config", "get", "weird", "--json")
		if p := cfgOne(t, doc); p["command"] != "cfg-weird" || p["value"] != "" || p["layer"] != "default" || strings.Contains(cfgParams(t, out), "leaked") {
			t.Errorf("config get weird = %v:\n%s", p, out)
		}
	})

	t.Run("sticky --json resets after each config subcommand", func(t *testing.T) {
		cfgUnsetenv(t, "MYAPP_PORT", "MYAPP_MODE")
		reg := NewSettings()
		DefineSetting(reg, "mode", SettingSpec[string]{
			Default: "drain",
			Validate: func(s string) error {
				if s != "drain" && s != "fast" {
					return errors.New("bad mode")
				}
				return nil
			},
		})
		o := []Option{WithName("myapp"), WithConfigPaths(t.TempDir()), WithSettings(reg), WithConfigCommand("")}
		root, _ := cfgBuild(t, o, cfgRunServe)

		// bare config --json -> bare config (text)
		outJSON, err := cfgDispatch(root, "config", "--json")
		if err != nil {
			t.Fatalf("config --json: %v", err)
		}
		cfgDecode(t, outJSON)
		outText, err := cfgDispatch(root, "config")
		if err != nil {
			t.Fatalf("bare config after --json: %v", err)
		}
		if !strings.HasPrefix(outText, "Config file:") {
			t.Errorf("bare config after config --json did not write text:\n%s", outText)
		}

		// config list --json -> config list (text)
		outJSON, err = cfgDispatch(root, "config", "list", "--json")
		if err != nil {
			t.Fatalf("config list --json: %v", err)
		}
		cfgDecode(t, outJSON)
		outText, err = cfgDispatch(root, "config", "list")
		if err != nil {
			t.Fatalf("config list after --json: %v", err)
		}
		if !strings.HasPrefix(outText, "Config file:") {
			t.Errorf("config list after --json did not write text:\n%s", outText)
		}

		// config get port --json -> config get port (text)
		outJSON, err = cfgDispatch(root, "config", "get", "port", "--json")
		if err != nil {
			t.Fatalf("config get port --json: %v", err)
		}
		cfgDecode(t, outJSON)
		outText, err = cfgDispatch(root, "config", "get", "port")
		if err != nil {
			t.Fatalf("config get port after --json: %v", err)
		}
		if !strings.HasPrefix(outText, "Config file:") {
			t.Errorf("config get port after --json did not write text:\n%s", outText)
		}

		// config get --json (Args error) -> config get port (text)
		if _, err = cfgDispatch(root, "config", "get", "--json"); err == nil {
			t.Fatalf("config get --json with 0 args unexpectedly succeeded")
		}
		outText, err = cfgDispatch(root, "config", "get", "port")
		if err != nil {
			t.Fatalf("config get port after Args error with --json: %v", err)
		}
		if !strings.HasPrefix(outText, "Config file:") {
			t.Errorf("config get port after Args error with --json did not write text:\n%s", outText)
		}

		// config check --json (pass and fail) -> config check (text)
		outJSON, err = cfgDispatch(root, "config", "check", "mode", "fast", "--json")
		if err != nil {
			t.Fatalf("config check --json: %v", err)
		}
		if !strings.Contains(outJSON, `"ok": true`) {
			t.Errorf("config check --json = %s", outJSON)
		}
		outText, err = cfgDispatch(root, "config", "check", "mode", "fast")
		if err != nil || outText != "mode: value accepted\n" {
			t.Errorf("config check after --json: out=%q err=%v", outText, err)
		}

		outJSON, err = cfgDispatch(root, "config", "check", "mode", "bogus", "--json")
		if err == nil || !strings.Contains(outJSON, `"ok": false`) {
			t.Errorf("failing config check --json: out=%q err=%v", outJSON, err)
		}
		outText, err = cfgDispatch(root, "config", "check", "mode", "bogus")
		if err == nil || outText != "" {
			t.Errorf("failing config check after --json wrote stdout=%q (err=%v), want empty stdout", outText, err)
		}
	})
}
