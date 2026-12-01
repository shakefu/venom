package venom

import (
	"log/slog"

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
}

// WithSettings selects the settings registry an App loads during Execute
// and Build. The default is DefaultSettings().
func WithSettings(s *Settings) Option {
	return func(cfg *appConfig) {
		cfg.settings.registry = s
	}
}

// WithSource attaches src as the dynamic settings layer, below the config
// file and above declared defaults. Each load subscribes to src and cancels
// the previous subscription.
func WithSource(src Source) Option {
	return func(cfg *appConfig) {
		cfg.settings.source = src
	}
}

// WithSourcePrefix sets the prefix of derived source keys: setting key
// "worker.memory" with prefix "myapp" reads source key
// "myapp.worker.memory". An empty prefix reads the bare setting key. The
// default prefix is the app name.
func WithSourcePrefix(prefix string) Option {
	return func(cfg *appConfig) {
		cfg.settings.sourcePrefix = &prefix
	}
}

// WithLogger sets the logger that reports rejected source values. Nil means
// slog.Default() at the time of logging.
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

// loadAppSettings implements settings@AppSettings: check settings against
// the commands' flag names, then load the registry from the App's viper
// instance.
func loadAppSettings(cfg *appConfig, v *viper.Viper, metas []*FuncMeta) error {
	reg := cfg.settings.registry
	if reg == nil {
		reg = defaultSettings
	}
	if err := reg.checkFlags(metas); err != nil {
		return err
	}
	return reg.load(cfg, v)
}
