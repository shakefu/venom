package venom

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
)

func execute46Serve(context.Context, int) error {
	panic("config reports must not invoke the application command")
}

// TestConfigParameterExecute46 exercises the public Execute entry point in a
// subprocess, including its real standard streams and exit status.
//
// yass: root@Venom::RETURN[19]#3db97208
// yass: settings@ConfigCommand::INPUT[1]#51402f93
// yass: settings@ConfigCommand::RETURN[10]#27445afb
// yass: settings@ConfigCommand::RETURN[14]#0a46ee81
// yass: settings@ConfigCommand::RETURN[15]#b21c48b4
// yass: settings@ConfigCommand::INVARIANT[3]#098af8a6
func TestConfigParameterExecute46(t *testing.T) {
	const childEnv = "VENOM_TEST_PARAMETER_EXECUTE_46"
	if mode := os.Getenv(childEnv); mode != "" {
		Register(&FuncMeta{
			FullName: funcName(execute46Serve), CommandPath: []string{"serve"},
			Params: []ParamMeta{{Name: "port", FlagName: "port", Type: "int", Default: "46", Desc: "listen port"}},
		})
		os.Args = append([]string{"execute46", "config"}, strings.Fields(mode)...)
		New(WithName("execute46"), WithConfigPaths(t.TempDir()),
			WithSettings(NewSettings()), WithConfigCommand("")).Execute(execute46Serve)
		os.Exit(0)
	}
	for _, mode := range []string{"bare", "list", "get port", "--json", "list --json", "get port --json"} {
		t.Run(mode, func(t *testing.T) {
			childMode := mode
			if mode == "bare" {
				childMode = " "
			}
			cmd := exec.Command(os.Args[0], "-test.run=^TestConfigParameterExecute46$")
			cmd.Env = append(os.Environ(), childEnv+"="+childMode, "EXECUTE46_PORT=47")
			var out, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &out, &stderr
			if err := cmd.Run(); err != nil {
				t.Fatalf("Execute: %v; stderr=%q", err, stderr.String())
			}
			if stderr.Len() != 0 {
				t.Errorf("stderr = %q, want no output", stderr.String())
			}
			if strings.Contains(mode, "--json") {
				var doc map[string]any
				if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
					t.Fatalf("JSON: %v; output=%q", err, out.String())
				}
				want := []any{map[string]any{
					"key": "port", "command": "serve", "env": "EXECUTE46_PORT",
					"config_key": "port", "source_key": "execute46.port", "type": "int",
					"description": "listen port", "default": float64(46), "value": float64(47),
					"layer": "env", "secret": false,
				}}
				if !reflect.DeepEqual(doc["parameters"], want) {
					t.Errorf("parameters = %#v, want %#v", doc["parameters"], want)
				}
			} else {
				for _, want := range []string{"port", "serve", "47", "env", "EXECUTE46_PORT", "listen port"} {
					if !strings.Contains(out.String(), want) {
						t.Errorf("report lacks %q: %s", want, out.String())
					}
				}
			}
		})
	}
}

// yass: settings@ConfigCommand::INPUT[8]#94b1d57f
// yass: settings@ConfigCommand::RETURN[14]#0a46ee81
func TestConfigParameterNames46(t *testing.T) {
	Register(&FuncMeta{
		FullName: funcName(execute46Serve), CommandPath: []string{"serve"},
		Params: []ParamMeta{{Name: "port", FlagName: "server-port", Type: "int", Default: "46"}},
	})
	for _, tc := range []struct {
		name, env, source string
		options           []Option
	}{
		{"derived", "MY_APP_SERVER_PORT", "my-app.server-port", nil},
		{"custom", "custom-low_SERVER_PORT", "svc.server-port", []Option{WithEnvPrefix("custom-low"), WithSourcePrefix("svc")}},
		{"empty source prefix", "MY_APP_SERVER_PORT", "server-port", []Option{WithSourcePrefix("")}},
		{"empty env prefix derives app", "MY_APP_SERVER_PORT", "my-app.server-port", []Option{WithEnvPrefix("")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := []Option{WithName("my-app"), WithSettings(NewSettings()), WithConfigPaths(t.TempDir()), WithConfigCommand("")}
			root, _, err := New(append(opts, tc.options...)...).Build(execute46Serve)
			if err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			root.SetOut(&out)
			root.SetErr(&out)
			root.SetArgs([]string{"config", "get", tc.source, "--json"})
			if err := root.Execute(); err != nil {
				t.Fatalf("get by source key %q: %v", tc.source, err)
			}
			var doc struct{ Parameters []map[string]any }
			if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
				t.Fatal(err)
			}
			if len(doc.Parameters) != 1 {
				t.Fatalf("parameters = %#v, want one", doc.Parameters)
			}
			row := doc.Parameters[0]
			for field, want := range map[string]string{"key": "server-port", "config_key": "server-port", "env": tc.env, "source_key": tc.source, "command": "serve"} {
				if row[field] != want {
					t.Errorf("%s = %#v, want %q", field, row[field], want)
				}
			}
		})
	}
}
