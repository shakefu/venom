package venom

import (
	"log/slog"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// settingsConfig holds the settings-related App options. See
// settings@SettingsOptions in settings.yass.yaml.
type settingsConfig struct {
	registry      *Settings
	source        Source
	sourcePrefix  *string
	logger        *slog.Logger
	allowEmptyEnv bool
	configCommand string // WithConfigCommand; see config_command.go
}

// WithSettings selects the settings registry an App loads during Execute
// and Build. The default is DefaultSettings().
func WithSettings(s *Settings) Option {
	return func(cfg *appConfig) {
		cfg.settings.registry = s
	}
}

// WithSource attaches src as the dynamic layer, below the config file and
// above declared defaults, for settings and for the executing command's flag
// parameters. Each settings load subscribes to src and cancels the previous
// subscription; a command reads its parameters from src once, when it starts.
func WithSource(src Source) Option {
	return func(cfg *appConfig) {
		cfg.settings.source = src
	}
}

// WithSourcePrefix sets the prefix of derived source keys for settings and
// flag parameters: setting key "worker.memory" with prefix "myapp" reads
// source key "myapp.worker.memory", and flag --port reads "myapp.port". An
// empty prefix reads the bare setting key or flag name. The default prefix
// is the app name.
func WithSourcePrefix(prefix string) Option {
	return func(cfg *appConfig) {
		cfg.settings.sourcePrefix = &prefix
	}
}

// WithLogger sets the logger that reports rejected source values of
// settings and flag parameters. Nil means slog.Default() at the time of
// logging.
func WithLogger(l *slog.Logger) Option {
	return func(cfg *appConfig) {
		cfg.settings.logger = l
	}
}

// WithAllowEmptyEnv makes an empty environment variable count as set, for
// flags and settings alike (viper's AllowEmptyEnv). By default an empty
// variable is treated as unset, so the next layer supplies the value.
func WithAllowEmptyEnv(allow bool) Option {
	return func(cfg *appConfig) {
		cfg.settings.allowEmptyEnv = allow
	}
}

// loadAppSettings implements settings@AppSettings. A name collision is
// returned as fatal and fails preparation. Any other load error is returned
// as deferred: preparation succeeds, Settings.Err reports it, and the root
// PersistentPreRunE returns it for a command that is not exempt.
func loadAppSettings(cfg *appConfig, v *viper.Viper, metas []*FuncMeta) (deferred, fatal error) {
	reg := cfg.settings.registry
	if reg == nil {
		reg = defaultSettings
	}
	reg.loadMu.Lock()
	defer reg.drain()
	defer reg.loadMu.Unlock()
	if err := reg.checkNames(cfg, metas); err != nil {
		reg.setErr(err)
		return nil, err
	}
	err := reg.load(cfg, v)
	reg.mu.Lock()
	reg.loadErr = err
	reg.loaded = true // a deferred value error still counts as loaded
	reg.mu.Unlock()
	return err, nil
}

// deferredLoadExempt implements settings@DeferredLoadExemptions: the
// top-level commands cobra and fang add for help, completion and man pages.
var deferredLoadExempt = map[string]bool{
	"help":                          true,
	"completion":                    true,
	cobra.ShellCompRequestCmd:       true,
	cobra.ShellCompNoDescRequestCmd: true,
	"man":                           true,
}

// settingsRunError returns the deferred settings load error for the
// executing command, or nil when there is none or the command is exempt.
func settingsRunError(cmd *cobra.Command, deferred error) error {
	if deferred == nil {
		return nil
	}
	if path := buildCommandPath(cmd); len(path) > 0 && deferredLoadExempt[path[0]] {
		return nil
	}
	return deferred
}
