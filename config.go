package venom

import (
	"errors"
	"strings"

	"github.com/spf13/cobra"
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

// unboundFlagValue takes the place of a flag an earlier dispatch bound to a
// config key: viper has no way to remove a binding, so the key is bound to
// this value instead, which reports the flag unchanged and holds no value.
// The key then no longer counts as set through the flag, and the flag's
// value, a secret included, is no longer reachable through viper. See
// settings@ConfigParameterResolution.
type unboundFlagValue string

func (f unboundFlagValue) HasChanged() bool    { return false }
func (f unboundFlagValue) Name() string        { return string(f) }
func (f unboundFlagValue) ValueString() string { return "" }
func (f unboundFlagValue) ValueType() string   { return "string" }

// bindCommandFlags binds flags and env vars for the currently executing
// command to the given viper instance and returns the config keys whose flags
// it bound. It finds the matching FuncMeta by comparing command paths, then
// binds each parameter's flag and env var.
func bindCommandFlags(cfg *appConfig, v *viper.Viper, cmd *cobra.Command, metas []*FuncMeta) []string {
	// Find the FuncMeta of the function the executing command runs.
	meta := metaForCommand(cmd, metas)
	if meta == nil {
		return nil
	}

	// Derive env prefix.
	prefix := cfg.envPrefix
	if prefix == "" {
		prefix = strings.ToUpper(strings.ReplaceAll(cfg.appName, "-", "_"))
	}

	var boundKeys []string
	for _, p := range meta.Params {
		configKey := flagToConfigKey(p.FlagName)
		envVar := flagToEnvVar(prefix, p.FlagName)

		if f := cmd.Flags().Lookup(p.FlagName); f != nil {
			_ = v.BindPFlag(configKey, f)
			boundKeys = append(boundKeys, configKey)
		}
		_ = v.BindEnv(configKey, envVar)
	}
	return boundKeys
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
