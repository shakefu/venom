package venom

import (
	"errors"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

// appConfig holds configuration for viper and cobra setup.
type appConfig struct {
	appName     string
	envPrefix   string
	version     string
	configPaths []string
	configName  string
	extensions  []extension
	settings    settingsConfig // settings options; see settings_options.go
}

// setupViper configures the given viper instance with the env prefix, config
// name, and config search paths derived from cfg, then attempts to read the
// config file. A "config file not found" error is swallowed; any other error
// is returned.
func setupViper(cfg *appConfig, v *viper.Viper) error {
	// Env prefix: use explicit envPrefix, or SCREAMING_SNAKE of appName.
	prefix := cfg.envPrefix
	if prefix == "" {
		prefix = strings.ToUpper(strings.ReplaceAll(cfg.appName, "-", "_"))
	}
	v.SetEnvPrefix(prefix)

	v.AutomaticEnv()
	v.AllowEmptyEnv(cfg.settings.allowEmptyEnv)

	// Replace hyphens with underscores so kebab-case flags match SCREAMING_SNAKE env vars.
	v.SetEnvKeyReplacer(strings.NewReplacer("-", "_"))

	// Config file name.
	configName := cfg.configName
	if configName == "" {
		configName = "." + cfg.appName
	}
	v.SetConfigName(configName)

	// Config search paths.
	paths := cfg.configPaths
	if len(paths) == 0 {
		paths = []string{".", "$HOME"}
	}
	for _, p := range paths {
		v.AddConfigPath(p)
	}

	// Read config file; ignore "not found" errors.
	if err := v.ReadInConfig(); err != nil {
		var notFound viper.ConfigFileNotFoundError
		if !errors.As(err, &notFound) {
			return err
		}
	}
	return nil
}

// flagBindings records, for one prepared command tree, the flag
// bindCommandFlags last bound to each config key on the App's viper instance
// and the parameter that declares it. Viper keeps a flag bound until the key
// is bound again and cobra keeps a parsed flag changed on its command, so on
// a tree that is dispatched more than once a flag an earlier command was
// given stays readable through viper. The built-in config command masks those
// flags while it reports plain parameters, and at no other time; see
// settings@ConfigParameterResolution. A nil *flagBindings records nothing and
// masks nothing.
type flagBindings struct {
	entries map[string]boundFlag // by config key, lower-cased as viper keys its bindings
}

// boundFlag is one flag binding bindCommandFlags made.
type boundFlag struct {
	flag  *pflag.Flag
	param ParamMeta
}

// record notes that bindCommandFlags bound f, the flag of parameter p, to
// key. It replaces what an earlier binding of key recorded, as that binding
// was replaced in viper, and keeps every other entry: a command that binds no
// flag leaves the earlier bindings in viper too.
func (fb *flagBindings) record(key string, f *pflag.Flag, p ParamMeta) {
	if fb == nil {
		return
	}
	if fb.entries == nil {
		fb.entries = map[string]boundFlag{}
	}
	fb.entries[strings.ToLower(key)] = boundFlag{flag: f, param: p}
}

// maskChanged binds to v, in place of every recorded flag that reports
// changed, a never-parsed flag of the same parameter, and returns the
// function that binds the changed flags again. Between the two, viper reports
// no key set through a flag an earlier dispatch was given and holds no such
// flag's value; afterwards it holds the bindings maskChanged found. A flag
// that does not report changed stays bound, so on a tree no flag was given to
// neither call touches viper.
func (fb *flagBindings) maskChanged(v *viper.Viper) (restore func()) {
	if fb == nil {
		return func() {}
	}
	masked := map[string]*pflag.Flag{}
	for key, b := range fb.entries {
		if !b.flag.Changed {
			continue
		}
		_ = v.BindPFlag(key, pristineFlag(b.param))
		masked[key] = b.flag
	}
	return func() {
		for key, f := range masked {
			_ = v.BindPFlag(key, f)
		}
	}
}

// pristineFlag returns a never-parsed flag of parameter p, registered as
// buildCommandLive registers the command's own: it reports unchanged and
// holds the parameter's default. The default comes from that fresh
// registration and not from the DefValue of the command's flag, which
// registerFlag redacts for a @secret parameter.
func pristineFlag(p ParamMeta) *pflag.Flag {
	c := &cobra.Command{Use: "pristine"}
	registerFlag(c, p)
	if f := c.Flags().Lookup(p.FlagName); f != nil {
		return f
	}
	// registerFlag makes no flag for a Type outside parameters@ParameterTypes,
	// so the flag bound for p was added by an extension. Any never-parsed flag
	// hides it.
	c.Flags().String(p.FlagName, "", "")
	return c.Flags().Lookup(p.FlagName)
}

// bindCommandFlags binds flags and env vars for the currently executing
// command to the given viper instance. It finds the matching FuncMeta by
// comparing command paths, then binds each parameter's flag and env var,
// recording each flag it binds in bound.
func bindCommandFlags(cfg *appConfig, v *viper.Viper, cmd *cobra.Command, metas []*FuncMeta, bound *flagBindings) {
	// Find the FuncMeta of the function the executing command runs.
	meta := metaForCommand(cmd, metas)
	if meta == nil {
		return
	}

	// Derive env prefix.
	prefix := cfg.envPrefix
	if prefix == "" {
		prefix = strings.ToUpper(strings.ReplaceAll(cfg.appName, "-", "_"))
	}

	for _, p := range meta.Params {
		configKey := flagToConfigKey(p.FlagName)
		envVar := flagToEnvVar(prefix, p.FlagName)

		if f := cmd.Flags().Lookup(p.FlagName); f != nil {
			_ = v.BindPFlag(configKey, f)
			bound.record(configKey, f, p)
		}
		_ = v.BindEnv(configKey, envVar)
	}
}

// buildCommandPath returns the command names from root to cmd, excluding the
// root command itself.
func buildCommandPath(cmd *cobra.Command) []string {
	var path []string
	for c := cmd; c != nil; c = c.Parent() {
		path = append(path, c.Name())
	}
	// Reverse and drop root.
	for i, j := 0, len(path)-1; i < j; i, j = i+1, j-1 {
		path[i], path[j] = path[j], path[i]
	}
	if len(path) > 0 {
		path = path[1:] // drop root command
	}
	return path
}

// pathsEqual returns true if two string slices are identical.
func pathsEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
