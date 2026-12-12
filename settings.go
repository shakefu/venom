package venom

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/spf13/viper"
)

// Source is an optional dynamic configuration layer for settings and command
// parameters. It ranks below the config file and above declared defaults and
// @default annotations. Venom imports no implementation; any type with these
// two methods satisfies it. See settings@Source in settings.yass.yaml and
// parameters@ParameterSource in parameters.yass.yaml.
type Source interface {
	// Lookup returns the cached value for key. No network I/O, never blocks on the
	// store, never writes a default. ok is false when the key is not in the cache.
	Lookup(key string) (value any, ok bool)
	// OnChange registers fn to be called after the source changes, with the keys whose
	// values were added, changed or removed. It returns a function that unregisters fn.
	OnChange(fn func(keys []string)) (cancel func())
}

// Layer names the configuration layer that supplied a setting's value.
type Layer string

// Layers, from lowest to highest precedence. LayerViper marks a value an
// extension wrote into viper with Set or SetDefault. LayerFlag marks a live
// parameter pinned by its command-line flag; see parameters@LiveFlagPin.
const (
	LayerDefault Layer = "default"
	LayerSource  Layer = "source"
	LayerConfig  Layer = "config"
	LayerEnv     Layer = "env"
	LayerViper   Layer = "viper"
	LayerFlag    Layer = "flag"
)

// ErrUnknownSetting is wrapped by Check when no setting matches the key.
var ErrUnknownSetting = errors.New("venom: unknown setting")

// SettingSpec declares a setting's default, description, conversion,
// validation and optional source-key override. See settings@SettingSpecFields.
type SettingSpec[T any] struct {
	// Default is used when no layer supplies a value.
	Default T
	// Desc is a human description, reported by List.
	Desc string
	// Parse converts a raw layer value (a string from the environment, a
	// typed value from the config file, or whatever the Source holds) to T.
	// When nil, the built-in conversion for T is used; T must then be one of
	// string, bool, int, int64, float64, time.Duration or []string.
	Parse func(raw any) (T, error)
	// Validate rejects a converted value. It also runs on Default at
	// declaration.
	Validate func(T) error
	// SourceKey overrides the derived source key ("<app>.<key>").
	SourceKey string
	// Namespace fixes the setting's names independently of the App that
	// loads it; libraries should always set it. Key "worker.memory" in
	// namespace "foo" has full key "foo.worker.memory", env name
	// FOO_WORKER_MEMORY, source key "foo.worker.memory" and config-file key
	// "foo.worker.memory" under every App. Empty means app-relative names.
	Namespace string
	// Secret redacts the value in List, Info, the rejected-source-value
	// warning and load and Check errors. Get and OnChange see the real value.
	Secret bool
}

// SettingInfo describes one declared setting. See settings@SettingInfoFields.
type SettingInfo struct {
	Key       string
	Env       string
	ConfigKey string
	SourceKey string
	Type      string
	Desc      string
	Default   any
	Value     any
	Layer     Layer
	Secret    bool
}

// Settings is a registry of declared settings and the state that resolves
// them. The zero value is not usable; call NewSettings. A package default
// registry backs NewSetting and LoadSettings.
type Settings struct {
	mu        sync.Mutex
	loadMu    sync.Mutex // serializes loads; see EnsureLoaded
	entries   map[string]settingEntry
	bySource  map[string][]settingEntry
	envPrefix string
	appName   string
	srcPrefix *string
	src       Source
	cancel    func()
	gen       uint64
	logger    *slog.Logger
	loaded    bool
	loadErr   error
	liveErrs  map[string]error // rejected values of live parameters; see settings@LiveValueErrors

	// Ordered OnChange delivery without holding mu; see unlockAndNotify.
	queue      []func()
	delivering bool
}

var defaultSettings = NewSettings()

// DefaultSettings returns the package default registry, which NewSetting
// declares on, LoadSettings loads, and an App loads unless WithSettings
// selects another.
func DefaultSettings() *Settings { return defaultSettings }

// NewSettings returns an empty registry.
func NewSettings() *Settings {
	s := &Settings{
		entries:  map[string]settingEntry{},
		bySource: map[string][]settingEntry{},
	}
	cfg := defaultConfig()
	s.envPrefix = envPrefixFor(&cfg)
	s.appName = cfg.appName
	return s
}

// LoadSettings loads the package default registry. It is Load on
// DefaultSettings; use it from a host process that runs no venom command.
func LoadSettings(opts ...Option) error { return defaultSettings.Load(opts...) }

// NewSetting declares a setting on the package default registry. It panics
// on an invalid or conflicting declaration; see settings@DefineSetting.
func NewSetting[T any](key string, spec SettingSpec[T]) *Setting[T] {
	return DefineSetting(defaultSettings, key, spec)
}

// DefineSetting declares a setting on registry s. It panics on an invalid
// key, a duplicate or overlapping key, an environment-name collision, a T
// with no built-in conversion and no Parse, or a default that fails
// Validate. See settings@DefineSetting.
func DefineSetting[T any](s *Settings, key string, spec SettingSpec[T]) *Setting[T] {
	if !settingKeyRE.MatchString(key) {
		panic(fmt.Sprintf("venom: invalid setting key %q", key))
	}
	if spec.Namespace != "" {
		if !settingKeyRE.MatchString(spec.Namespace) {
			panic(fmt.Sprintf("venom: setting %q: invalid namespace %q", key, spec.Namespace))
		}
		key = spec.Namespace + "." + key
	}
	parse := spec.Parse
	if parse == nil {
		conv, ok := builtinConverter[T]()
		if !ok {
			panic(fmt.Sprintf("venom: setting %q: type %s needs a Parse function", key, reflect.TypeFor[T]()))
		}
		parse = conv
	}
	if spec.Validate != nil {
		if err := spec.Validate(spec.Default); err != nil {
			panic(fmt.Sprintf("venom: setting %q: invalid default: %v", key, err))
		}
	}
	st := newSetting(s, key, spec, parse)

	s.mu.Lock()
	if err := s.checkNewLocked(st, nil); err != nil {
		s.mu.Unlock()
		panic(err.Error())
	}
	s.entries[key] = st
	s.nameLocked(st)
	var pending []func()
	if s.loaded {
		if f := s.resolveLocked(st); f != nil {
			pending = append(pending, f)
		}
	}
	s.unlockAndNotify(pending)
	return st
}

// newSetting builds an undeclared handle for key holding its default.
func newSetting[T any](s *Settings, key string, spec SettingSpec[T], parse func(any) (T, error)) *Setting[T] {
	st := &Setting[T]{
		settingBase: settingBase{
			key:         key,
			desc:        spec.Desc,
			typeName:    reflect.TypeFor[T]().String(),
			srcOverride: spec.SourceKey,
			envSuffix:   settingEnvSuffix(key),
			namespaced:  spec.Namespace != "",
			secret:      spec.Secret,
		},
		reg:      s,
		def:      spec.Default,
		parse:    parse,
		validate: spec.Validate,
	}
	st.state.Store(&settingState[T]{value: spec.Default, layer: LayerDefault})
	return st
}

// checkNewLocked reports, with the settings@SettingPanics message, why st
// cannot join the registry's entries and extra (settings about to be added).
// The caller holds s.mu.
func (s *Settings) checkNewLocked(st settingEntry, extra map[string]settingEntry) error {
	b := st.base()
	key := b.key
	if _, dup := s.entries[key]; dup {
		return fmt.Errorf("venom: setting %q already declared", key)
	}
	if _, dup := extra[key]; dup {
		return fmt.Errorf("venom: setting %q already declared", key)
	}
	check := func(other string, e settingEntry) error {
		if isKeyPrefix(other, key) || isKeyPrefix(key, other) {
			return fmt.Errorf("venom: setting %q overlaps setting %q: one key is a prefix of the other", key, other)
		}
		ob := e.base()
		if ob.namespaced == b.namespaced && ob.envSuffix == b.envSuffix {
			return fmt.Errorf("venom: settings %q and %q share environment suffix %q", key, other, b.envSuffix)
		}
		if fk := b.fixedSourceKey(); fk != "" && fk == ob.fixedSourceKey() {
			return fmt.Errorf("venom: settings %q and %q share source key %q", key, other, fk)
		}
		return nil
	}
	for _, other := range s.sortedKeysLocked() {
		if err := check(other, s.entries[other]); err != nil {
			return err
		}
	}
	for other, e := range extra {
		if err := check(other, e); err != nil {
			return err
		}
	}
	return nil
}

// Load configures a fresh viper instance from opts exactly as an App does
// (name, env prefix, config name and paths, WithViper callbacks), reads
// every setting's environment and config-file values through it, attaches
// the WithSource source if any, and resolves every setting. On error no
// value and no source changes, except when only settings declared by live
// parameters failed (settings@LiveValueErrors): then the load applies and
// the error is still returned. See settings@Settings.Load.
func (s *Settings) Load(opts ...Option) error {
	s.loadMu.Lock()
	err := s.loadOpts(opts)
	s.loadMu.Unlock()
	s.drain()
	return err
}

// EnsureLoaded loads the registry as Load does unless it is already loaded,
// in which case it returns nil and leaves the existing configuration and
// source alone. The check and the load are one step with respect to other
// loads, so a library can call it whether or not its host's App loads the
// registry. See settings@Settings.EnsureLoaded.
func (s *Settings) EnsureLoaded(opts ...Option) error {
	s.loadMu.Lock()
	var err error
	if !s.Loaded() {
		err = s.loadOpts(opts)
	}
	s.loadMu.Unlock()
	s.drain()
	return err
}

// EnsureSettingsLoaded is EnsureLoaded on DefaultSettings.
func EnsureSettingsLoaded(opts ...Option) error { return defaultSettings.EnsureLoaded(opts...) }

// Loaded reports whether a load has applied to the registry: a Load,
// LoadSettings or EnsureLoaded that returned nil or that applied with only
// live parameters' values rejected (settings@LiveValueErrors), or an App's
// preparation, including one that deferred a bad value. It never reverts to false, not
// even after Detach or a later failed load. See settings@Settings.Loaded.
func (s *Settings) Loaded() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loaded
}

// loadOpts runs a direct load; the caller holds loadMu and calls drain.
func (s *Settings) loadOpts(opts []Option) error {
	cfg := defaultConfig()
	for _, opt := range opts {
		opt(&cfg)
	}
	err := s.loadWith(&cfg)
	s.setErr(err)
	return err
}

// drain delivers OnChange callbacks a load queued while holding loadMu.
func (s *Settings) drain() {
	s.mu.Lock()
	s.unlockAndNotify(nil)
}

// queueAndUnlock queues pending callbacks for a later drain and releases mu.
func (s *Settings) queueAndUnlock(pending []func()) {
	s.queue = append(s.queue, pending...)
	s.mu.Unlock()
}

func (s *Settings) loadWith(cfg *appConfig) error {
	if err := s.checkNames(cfg, nil); err != nil {
		return err
	}
	v := viper.New()
	if err := setupViper(cfg, v); err != nil {
		return err
	}
	for _, ext := range cfg.extensions {
		if ext.target == extTargetViper && ext.viper != nil {
			if err := ext.viper(v); err != nil {
				return err
			}
		}
	}
	_, err := s.load(cfg, v)
	return err
}

// Err returns the error of the most recent load, including one an App
// deferred during Execute or Build, or nil. See settings@Settings.Err.
func (s *Settings) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadErr
}

func (s *Settings) setErr(err error) {
	s.mu.Lock()
	s.loadErr = err
	s.mu.Unlock()
}

// staticVal is a viper-layer value captured at load time.
type staticVal struct {
	value any
	layer Layer
}

// load implements settings@Settings.Load against an already configured
// viper instance. Viper is read only here, under s.mu.
func (s *Settings) load(cfg *appConfig, v *viper.Viper) (applied bool, err error) {
	prefix := envPrefixFor(cfg)
	src := cfg.settings.source

	s.mu.Lock()
	keys := s.sortedKeysLocked()
	statics := make(map[string]*staticVal, len(keys))
	var errs []error
	liveErrs := map[string]error{}
	for _, key := range keys {
		e := s.entries[key]
		envName := e.base().envNameFor(prefix)
		_ = v.BindEnv(key, envName)
		if !v.IsSet(key) {
			continue
		}
		raw := v.Get(key)
		layer := LayerViper
		if val, ok := viperEnvValue(prefix, envName, key, cfg.settings.allowEmptyEnv); ok && raw == any(val) {
			layer = LayerEnv
		} else if v.InConfig(key) {
			layer = LayerConfig
		}
		conv, err := e.convert(raw)
		if err != nil {
			err = fmt.Errorf("venom: setting %q from %s: %w", key, layer, e.base().redactErr(err))
			errs = append(errs, err)
			// Only an environment or config-file value of a live parameter
			// qualifies; a WithViper value fails the load as before
			// (settings@LiveValueErrors).
			if e.base().live != nil && (layer == LayerEnv || layer == LayerConfig) {
				liveErrs[key] = err
			}
			continue
		}
		statics[key] = &staticVal{value: conv, layer: layer}
	}
	if len(errs) > len(liveErrs) {
		s.mu.Unlock()
		return false, errors.Join(errs...)
	}
	// Only live parameters failed: they keep the value of the previous
	// applied load and the rest applies (settings@LiveValueErrors).
	for key := range liveErrs {
		statics[key] = s.entries[key].base().static
	}
	// Supersede the previous subscription before subscribing again.
	s.gen++
	gen := s.gen
	oldCancel := s.cancel
	s.cancel, s.src = nil, nil
	s.mu.Unlock()

	if oldCancel != nil {
		oldCancel()
	}
	var cancel func()
	if src != nil {
		cancel = src.OnChange(func(keys []string) { s.sourceChanged(gen, keys) })
	}

	s.mu.Lock()
	if s.gen != gen {
		// A concurrent Load or Detach superseded this one.
		s.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		return false, nil
	}
	s.envPrefix = prefix
	s.appName = cfg.appName
	s.srcPrefix = cfg.settings.sourcePrefix
	s.logger = cfg.settings.logger
	s.src, s.cancel = src, cancel
	s.loaded = true
	s.liveErrs = nil
	if len(liveErrs) > 0 {
		s.liveErrs = liveErrs
	}
	s.bySource = map[string][]settingEntry{}
	var pending []func()
	for _, key := range keys {
		e := s.entries[key]
		e.base().static = statics[key]
		s.nameLocked(e)
		if f := s.resolveLocked(e); f != nil {
			pending = append(pending, f)
		}
	}
	// Entries declared concurrently with this load have no snapshot yet.
	for key, e := range s.entries {
		if !containsKey(keys, key) {
			s.nameLocked(e)
			if f := s.resolveLocked(e); f != nil {
				pending = append(pending, f)
			}
		}
	}
	s.queueAndUnlock(pending)
	return true, errors.Join(errs...)
}

// Detach cancels the source subscription and re-resolves every setting
// without the source layer. See settings@Settings.Detach.
func (s *Settings) Detach() {
	s.mu.Lock()
	s.gen++
	cancel := s.cancel
	s.cancel, s.src = nil, nil
	var pending []func()
	for _, key := range s.sortedKeysLocked() {
		if f := s.resolveLocked(s.entries[key]); f != nil {
			pending = append(pending, f)
		}
	}
	s.unlockAndNotify(pending)
	if cancel != nil {
		cancel()
	}
}

// sourceChanged implements settings@SourceUpdate.
func (s *Settings) sourceChanged(gen uint64, keys []string) {
	s.mu.Lock()
	if s.gen != gen || s.src == nil {
		s.mu.Unlock()
		return
	}
	var pending []func()
	seen := map[settingEntry]bool{}
	for _, k := range keys {
		for _, e := range s.bySource[k] {
			if seen[e] {
				continue
			}
			seen[e] = true
			if f := s.resolveLocked(e); f != nil {
				pending = append(pending, f)
			}
		}
	}
	s.unlockAndNotify(pending)
}

// resolveLocked applies settings@SettingPrecedence to one entry and returns
// its pending OnChange delivery, or nil when the value did not change.
func (s *Settings) resolveLocked(e settingEntry) func() {
	b := e.base()
	if pin := b.flagPin; pin != nil {
		return e.store(pin.value, pin.layer) // parameters@LiveFlagPin
	}
	if st := b.static; st != nil {
		return e.store(st.value, st.layer)
	}
	if s.src != nil {
		if raw, ok := s.src.Lookup(b.sourceKey); ok {
			v, err := e.convert(raw)
			if err != nil {
				s.warnLocked(b, raw, err)
				return nil
			}
			b.warned = nil
			return e.store(v, LayerSource)
		}
	}
	b.warned = nil
	return e.storeDefault()
}

// warnLocked logs a rejected source value once per (key, value) until the
// key next resolves cleanly.
func (s *Settings) warnLocked(b *settingBase, raw any, err error) {
	id := fmt.Sprintf("%T:%#v", raw, raw)
	if _, done := b.warned[id]; done {
		return
	}
	if b.warned == nil {
		b.warned = map[string]struct{}{}
	}
	b.warned[id] = struct{}{}
	logger := s.logger
	if logger == nil {
		logger = slog.Default()
	}
	logger.Warn("venom: rejected source value; keeping last good value",
		"setting", b.key, "source_key", b.sourceKey, "value", b.redact(raw), "error", b.redactErr(err))
}

// unlockAndNotify releases s.mu and delivers pending OnChange callbacks in
// resolution order, one at a time, without holding s.mu. Whichever goroutine
// finds the queue idle drains it.
func (s *Settings) unlockAndNotify(pending []func()) {
	s.queue = append(s.queue, pending...)
	if s.delivering || len(s.queue) == 0 {
		s.mu.Unlock()
		return
	}
	s.delivering = true
	for len(s.queue) > 0 {
		f := s.queue[0]
		s.queue[0] = nil
		s.queue = s.queue[1:]
		s.mu.Unlock()
		func() {
			defer func() {
				if r := recover(); r != nil {
					s.mu.Lock()
					s.delivering = false
					s.mu.Unlock()
					panic(r)
				}
			}()
			f()
		}()
		s.mu.Lock()
	}
	s.delivering = false
	s.mu.Unlock()
}

// nameLocked derives an entry's environment name and source key from the
// registry's current naming and indexes it by source key.
func (s *Settings) nameLocked(e settingEntry) {
	b := e.base()
	b.envName = b.envNameFor(s.envPrefix)
	b.sourceKey = b.sourceKeyFor(s.appName, s.srcPrefix)
	s.bySource[b.sourceKey] = append(s.bySource[b.sourceKey], e)
}

func (s *Settings) sortedKeysLocked() []string {
	keys := make([]string, 0, len(s.entries))
	for k := range s.entries {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Check reports whether value would be accepted for the setting with the
// given setting key or, failing that, source key, without applying it. See
// settings@Settings.Check.
func (s *Settings) Check(key string, value any) error {
	s.mu.Lock()
	e, ok := s.entries[key]
	if !ok {
		if es := s.bySource[key]; len(es) > 0 {
			e, ok = es[0], true
		}
	}
	s.mu.Unlock()
	if !ok {
		return fmt.Errorf("%w %q", ErrUnknownSetting, key)
	}
	if _, err := e.convert(value); err != nil {
		return fmt.Errorf("venom: setting %q: %w", e.base().key, e.base().redactErr(err))
	}
	return nil
}

// List returns every declared setting, sorted by key. See
// settings@Settings.List.
func (s *Settings) List() []SettingInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]SettingInfo, 0, len(s.entries))
	for _, key := range s.sortedKeysLocked() {
		out = append(out, s.entries[key].info())
	}
	return out
}

// checkNames implements the name collision errors of settings@Settings.Load
// and settings@AppSettings: under cfg's naming, no two settings may share an
// environment name or source key, and no setting may collide with a flag of
// metas by key, dotted prefix or environment name. With a Source configured,
// no setting's source key may equal a flag's or be a dotted prefix of one, or
// have one as a dotted prefix.
func (s *Settings) checkNames(cfg *appConfig, metas []*FuncMeta) error {
	prefix := envPrefixFor(cfg)
	s.mu.Lock()
	defer s.mu.Unlock()
	envs := map[string]string{}
	srcs := map[string]string{}
	for _, key := range s.sortedKeysLocked() {
		b := s.entries[key].base()
		env := b.envNameFor(prefix)
		if other, dup := envs[env]; dup {
			return fmt.Errorf("venom: settings %q and %q share environment variable %q", other, key, env)
		}
		envs[env] = key
		src := b.sourceKeyFor(cfg.appName, cfg.settings.sourcePrefix)
		if other, dup := srcs[src]; dup {
			return fmt.Errorf("venom: settings %q and %q share source key %q", other, key, src)
		}
		srcs[src] = key
		for _, m := range metas {
			for _, p := range m.Params {
				if p.Live && p.FlagName == key && b.live != nil {
					continue // the live parameter that declares this setting
				}
				if p.FlagName == key || isKeyPrefix(p.FlagName, key) {
					return fmt.Errorf("venom: setting %q collides with flag %q", key, p.FlagName)
				}
				if fe := flagToEnvVar(prefix, p.FlagName); fe == env {
					return fmt.Errorf("venom: setting %q and flag %q share environment variable %q", key, p.FlagName, env)
				}
				if cfg.settings.source == nil {
					continue
				}
				if fs := paramSourceKey(cfg, p.FlagName); fs == src {
					return fmt.Errorf("venom: setting %q and flag %q share source key %q", key, p.FlagName, src)
				} else if isKeyPrefix(fs, src) || isKeyPrefix(src, fs) {
					return fmt.Errorf("venom: setting %q (source key %q) and flag %q (source key %q) overlap: one source key is a prefix of the other", key, src, p.FlagName, fs)
				}
			}
		}
	}
	return nil
}

// OneOf returns a Validate function that accepts only the listed values,
// for enum-like settings such as OneOf("host", "worker").
func OneOf[T comparable](allowed ...T) func(T) error {
	return func(v T) error {
		for _, a := range allowed {
			if v == a {
				return nil
			}
		}
		return fmt.Errorf("%#v is not one of %v", v, allowed)
	}
}

// settingKeyRE implements settings@SettingKeyGrammar.
var settingKeyRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*(\.[a-z0-9][a-z0-9_-]*)*$`)

// settingEnvSuffix implements the environment suffix of settings@SettingNaming.
func settingEnvSuffix(key string) string {
	return strings.ToUpper(strings.NewReplacer(".", "_", "-", "_").Replace(key))
}

// isKeyPrefix reports whether prefix is a proper dotted-path prefix of key.
func isKeyPrefix(prefix, key string) bool {
	return strings.HasPrefix(key, prefix+".")
}

func containsKey(keys []string, k string) bool {
	i := sort.SearchStrings(keys, k)
	return i < len(keys) && keys[i] == k
}

// viperAutoEnvValue returns the environment value viper's AutomaticEnv reads
// for key, replacing "-" with "_" and honouring the AllowEmptyEnv policy.
func viperAutoEnvValue(prefix, key string, allowEmpty bool) (string, bool) {
	r := strings.NewReplacer("-", "_")
	auto := strings.ToUpper(key)
	if prefix != "" {
		auto = strings.ToUpper(prefix + "_" + key)
	}
	if val, ok := os.LookupEnv(r.Replace(auto)); ok && (val != "" || allowEmpty) {
		return val, true
	}
	return "", false
}

// viperEnvValue returns the environment value viper reads for key, in
// viper's lookup order: the AutomaticEnv name (prefix and key upper-cased),
// then the bound name envName, each with "-" replaced by "_" as setupViper's
// key replacer does, honouring the AllowEmptyEnv policy. It lets a load
// attribute a value to the environment even when the two names differ, as
// they do for a lower-case WithEnvPrefix.
func viperEnvValue(prefix, envName, key string, allowEmpty bool) (string, bool) {
	if val, ok := viperAutoEnvValue(prefix, key, allowEmpty); ok {
		return val, true
	}
	r := strings.NewReplacer("-", "_")
	if val, ok := os.LookupEnv(r.Replace(envName)); ok && (val != "" || allowEmpty) {
		return val, true
	}
	return "", false
}

// envPrefixFor derives the environment prefix exactly as setupViper does.
func envPrefixFor(cfg *appConfig) string {
	if cfg.envPrefix != "" {
		return cfg.envPrefix
	}
	return strings.ToUpper(strings.ReplaceAll(cfg.appName, "-", "_"))
}

// settingBase is the type-independent part of a setting. Fields other than
// the immutable declaration are guarded by the owning registry's mu.
type settingBase struct {
	key         string
	desc        string
	typeName    string
	srcOverride string
	envSuffix   string

	namespaced bool
	secret     bool

	envName   string
	sourceKey string
	static    *staticVal
	flagPin   *staticVal // a live parameter's flag value; see parameters@LiveFlagPin
	live      *liveDecl  // non-nil for a setting declared by a live parameter
	warned    map[string]struct{}
}

// redactionMarker replaces a secret value; see settings@SecretRedaction.
const redactionMarker = "****"

// redact implements value redaction of settings@SecretRedaction.
func (b *settingBase) redact(v any) any {
	if !b.secret || v == nil {
		return v
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Slice, reflect.Map, reflect.String:
		if rv.Len() == 0 {
			return v
		}
	default:
		if rv.IsZero() {
			return v
		}
	}
	return redactionMarker
}

// redactErr implements error redaction of settings@SecretRedaction: for a
// secret setting it drops err's text entirely, since a conversion, Parse or
// Validate error may quote, escape or split the value.
func (b *settingBase) redactErr(err error) error {
	if !b.secret || err == nil {
		return err
	}
	return redactedError(fmt.Sprintf("invalid value for %s (redacted)", b.typeName))
}

// redactedError is an error message with secret text removed; it does not
// unwrap to the original error.
type redactedError string

func (e redactedError) Error() string { return string(e) }

// envNameFor implements the environment name of settings@SettingNaming.
func (b *settingBase) envNameFor(prefix string) string {
	if b.namespaced {
		return b.envSuffix
	}
	return flagToEnvVar(prefix, b.envSuffix)
}

// fixedSourceKey returns the source key that no App option can change, or
// "" for an app-relative setting without SourceKey.
func (b *settingBase) fixedSourceKey() string {
	switch {
	case b.srcOverride != "":
		return b.srcOverride
	case b.namespaced:
		return b.key
	}
	return ""
}

// sourceKeyFor implements the source key of settings@SettingNaming.
func (b *settingBase) sourceKeyFor(appName string, srcPrefix *string) string {
	if fk := b.fixedSourceKey(); fk != "" {
		return fk
	}
	switch {
	case srcPrefix != nil && *srcPrefix == "":
		return b.key
	case srcPrefix != nil:
		return *srcPrefix + "." + b.key
	}
	return appName + "." + b.key
}

// settingEntry is the type-erased view the registry uses.
type settingEntry interface {
	base() *settingBase
	convert(raw any) (any, error)
	store(value any, layer Layer) func()
	storeDefault() func()
	info() SettingInfo
	current() any
}

type settingState[T any] struct {
	value T
	layer Layer
}

// Setting is a typed handle to a declared setting. Get is lock-free and
// safe for concurrent use.
type Setting[T any] struct {
	settingBase
	reg      *Settings
	def      T
	parse    func(any) (T, error)
	validate func(T) error
	state    atomic.Pointer[settingState[T]]

	cbMu   sync.Mutex
	cbs    map[uint64]func(old, new T)
	nextCb uint64
}

// Get returns the setting's current resolved value. See settings@Setting.Get.
func (st *Setting[T]) Get() T { return st.state.Load().value }

// Key returns the setting key.
func (st *Setting[T]) Key() string { return st.key }

// Check reports whether value would be accepted for this setting, without
// applying it.
func (st *Setting[T]) Check(value any) error {
	if _, err := st.convertT(value); err != nil {
		return fmt.Errorf("venom: setting %q: %w", st.key, st.redactErr(err))
	}
	return nil
}

// Info describes this setting.
func (st *Setting[T]) Info() SettingInfo {
	st.reg.mu.Lock()
	defer st.reg.mu.Unlock()
	return st.info()
}

// OnChange registers fn to run when the resolved value changes. It returns
// a function that unregisters fn. See settings@Setting.OnChange.
func (st *Setting[T]) OnChange(fn func(old, new T)) (cancel func()) {
	st.cbMu.Lock()
	defer st.cbMu.Unlock()
	if st.cbs == nil {
		st.cbs = map[uint64]func(old, new T){}
	}
	id := st.nextCb
	st.nextCb++
	st.cbs[id] = fn
	return func() {
		st.cbMu.Lock()
		delete(st.cbs, id)
		st.cbMu.Unlock()
	}
}

func (st *Setting[T]) base() *settingBase { return &st.settingBase }

func (st *Setting[T]) current() any { return st.state.Load().value }

func (st *Setting[T]) convertT(raw any) (T, error) {
	v, err := st.parse(raw)
	if err != nil {
		return v, err
	}
	if st.validate != nil {
		if err := st.validate(v); err != nil {
			var zero T
			return zero, err
		}
	}
	return v, nil
}

func (st *Setting[T]) convert(raw any) (any, error) {
	v, err := st.convertT(raw)
	if err != nil {
		return nil, err
	}
	return v, nil
}

func (st *Setting[T]) storeDefault() func() { return st.storeT(st.def, LayerDefault) }

func (st *Setting[T]) store(value any, layer Layer) func() {
	return st.storeT(value.(T), layer)
}

func (st *Setting[T]) storeT(value T, layer Layer) func() {
	old := st.state.Load()
	if old.layer == layer && reflect.DeepEqual(old.value, value) {
		return nil
	}
	st.state.Store(&settingState[T]{value: value, layer: layer})
	if reflect.DeepEqual(old.value, value) {
		return nil
	}
	oldV := old.value
	return func() {
		st.cbMu.Lock()
		ids := make([]uint64, 0, len(st.cbs))
		for id := range st.cbs {
			ids = append(ids, id)
		}
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		fns := make([]func(old, new T), 0, len(ids))
		for _, id := range ids {
			fns = append(fns, st.cbs[id])
		}
		st.cbMu.Unlock()
		for _, fn := range fns {
			fn(oldV, value)
		}
	}
}

func (st *Setting[T]) info() SettingInfo {
	cur := st.state.Load()
	return SettingInfo{
		Key:       st.key,
		Env:       st.envName,
		ConfigKey: st.key,
		SourceKey: st.sourceKey,
		Type:      st.typeName,
		Desc:      st.desc,
		Default:   st.redact(st.def),
		Value:     st.redact(cur.value),
		Layer:     cur.layer,
		Secret:    st.secret,
	}
}
