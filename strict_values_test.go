package venom

import (
	"context"
	"testing"
)

// strictGot records what the strict-value test command received.
var strictGot struct {
	ran bool
	pin int
}

func strictPin(ctx context.Context, pin int) error {
	strictGot.ran, strictGot.pin = true, pin
	return nil
}

func init() {
	Register(&FuncMeta{
		FullName:    funcName(strictPin),
		CommandPath: []string{"strict-pin"},
		Params:      []ParamMeta{{Name: "pin", Type: "int", FlagName: "pin", Secret: true}},
	})
}

// TestFlagValueStrictConversion: an environment, config-file or extension
// value of an int, float64, bool or time.Duration parameter that does not
// convert fails the command with the flag name and the conversion error,
// instead of reaching the function as zero.
//
// yass: parameters@ValueResolution::ERROR[4]#fccbeb57
// yass: parameters@ValueResolution::ERROR[6]#b0511a39
func TestFlagValueStrictConversion(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T) []Option
		want  string
	}{
		{"env text", func(t *testing.T) []Option { t.Setenv("MYAPP_PORT", "many"); return nil },
			`venom: flag "port": invalid integer "many"`},
		{"env base prefix", func(t *testing.T) []Option { t.Setenv("MYAPP_PORT", "0x10"); return nil },
			`venom: flag "port": invalid integer "0x10"`},
		{"config fraction", func(t *testing.T) []Option { return writeConfig(t, "port: 1.5\n") },
			`venom: flag "port": number 1.5 is not an integer`},
		{"env duration without unit", func(t *testing.T) []Option { t.Setenv("MYAPP_TIMEOUT", "30"); return nil },
			`venom: flag "timeout": invalid duration "30"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := psExec(t, psApp(t, tc.setup(t)...), "ps-serve")
			if err == nil || err.Error() != tc.want {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			if psGot.ran {
				t.Error("command function ran with a value that does not convert")
			}
		})
	}
}

// TestFlagValueStrictConversionValid: values that convert still resolve,
// and an empty value counted as set under WithAllowEmptyEnv is zero.
//
// yass: parameters@ValueResolution::RETURN[1]#966e68f1
func TestFlagValueStrictConversionValid(t *testing.T) {
	t.Setenv("MYAPP_PORT", " 2222 ")
	t.Setenv("MYAPP_TIMEOUT", "90s")
	if err := psExec(t, psApp(t), "ps-serve"); err != nil {
		t.Fatal(err)
	}
	if psGot.port != 2222 || psGot.timeout.String() != "1m30s" {
		t.Errorf("port=%d timeout=%s, want 2222 and 1m30s", psGot.port, psGot.timeout)
	}
	t.Setenv("MYAPP_PORT", "")
	if err := psExec(t, psApp(t, WithAllowEmptyEnv(true)), "ps-serve"); err != nil {
		t.Fatal(err)
	}
	if psGot.port != 0 {
		t.Errorf("port = %d, want 0 for an empty value", psGot.port)
	}
}

// TestFlagValueStrictConversionSecret: for a @secret parameter the
// conversion error's text is replaced by the redacted text.
//
// yass: parameters@ValueResolution::ERROR[5]#ea8fd54e
func TestFlagValueStrictConversionSecret(t *testing.T) {
	t.Setenv("MYAPP_PIN", "hunter2")
	strictGot.ran = false
	root, _, err := psApp(t).Build(strictPin)
	if err != nil {
		t.Fatal(err)
	}
	err = psDispatch(root, "strict-pin")
	const want = `venom: flag "pin": invalid value for int (redacted)`
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
	if strictGot.ran {
		t.Error("command function ran")
	}
}
