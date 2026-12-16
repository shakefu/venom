package venom

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/fang"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// Option configures an App before execution.
type Option func(*appConfig)

// WithName overrides the derived application name.
func WithName(name string) Option {
	return func(cfg *appConfig) {
		cfg.appName = name
	}
}

// WithEnvPrefix sets the environment variable prefix used by viper.
// When empty, the prefix is derived from the app name in SCREAMING_SNAKE_CASE.
func WithEnvPrefix(prefix string) Option {
	return func(cfg *appConfig) {
		cfg.envPrefix = prefix
	}
}

// WithVersion sets the version string reported by --version. When unset,
// the version is resolved from runtime/debug.ReadBuildInfo, then VCS
// revision, then a build timestamp — see runtime@Version in
// runtime.yass.yaml.
func WithVersion(version string) Option {
	return func(cfg *appConfig) {
		cfg.version = version
	}
}

// WithConfigName sets the config file name (without extension) that viper
// searches for. The default is ".<appName>".
func WithConfigName(name string) Option {
	return func(cfg *appConfig) {
		cfg.configName = name
	}
}

// WithConfigPaths sets the directories viper searches for a config file.
// The default is [".", "$HOME"].
func WithConfigPaths(paths ...string) Option {
	return func(cfg *appConfig) {
		cfg.configPaths = paths
	}
}

// App holds configuration and provides Execute and Build methods. Each call
// to Execute or Build produces a fresh cobra tree and viper instance; the
// App itself is reusable.
type App struct {
	cfg appConfig
}

// New creates an App with the given options. Use App.Execute to run the CLI
// or App.Build to obtain the constructed artifacts for custom dispatch.
func New(opts ...Option) *App {
	a := &App{
		cfg: defaultConfig(),
	}
	for _, opt := range opts {
		opt(&a.cfg)
	}
	return a
}

// Execute resolves metadata for the given command functions and runs the CLI.
// On error it prints to stderr and calls os.Exit(1) (or the ExitCoder code).
// The error is printed once: a preparation error as a plain line, and an
// error from dispatch by renderDispatchError alone (runtime@App.Execute).
func (a *App) Execute(fns ...interface{}) {
	if err := a.run(context.Background(), fns); err != nil {
		var dispatched dispatchError
		if !errors.As(err, &dispatched) {
			fmt.Fprintln(os.Stderr, err)
		}
		os.Exit(errorExitCode(err))
	}
}

// dispatchError marks an error fang's dispatch returned, which the error
// handler has already printed.
type dispatchError struct{ error }

func (e dispatchError) Unwrap() error { return e.error }

// usageErrorPrefixes are the message prefixes fang treats as usage errors.
var usageErrorPrefixes = []string{
	"flag needs an argument:",
	"unknown flag:",
	"unknown shorthand flag:",
	"unknown command",
	"invalid argument",
}

// renderDispatchError is the fang error handler Execute installs. It keeps
// fang's styled block but writes the message exactly as the error gives it,
// implementing runtime@DispatchErrorRendering.
func renderDispatchError(w io.Writer, styles fang.Styles, err error) {
	msg := err.Error()
	fmt.Fprintln(w, styles.ErrorHeader.String())
	// Each line is rendered alone: lipgloss pads the lines of one block to
	// its widest line, which would add trailing spaces to the message. A
	// negative tab width keeps lipgloss from turning tabs into spaces.
	text := styles.ErrorText.UnsetTransform().UnsetWidth().TabWidth(-1)
	for _, line := range strings.Split(msg, "\n") {
		if line == "" {
			fmt.Fprintln(w)
			continue
		}
		fmt.Fprintln(w, text.Render(line))
	}
	fmt.Fprintln(w)
	for _, prefix := range usageErrorPrefixes {
		if strings.HasPrefix(msg, prefix) {
			fmt.Fprintln(w, styles.ErrorText.UnsetWidth().Render("Try")+
				styles.Program.Flag.Render(" --help ")+
				styles.ErrorText.UnsetWidth().UnsetMargins().UnsetTransform().Render("for usage."))
			fmt.Fprintln(w)
			return
		}
	}
}

// errorExitCode maps an error to a process exit code, implementing
// runtime@CommandCompletion in runtime.yass.yaml:
//
//   - nil error          → 0
//   - error has ErrorCode → that code
//   - any other error    → 1
//
// Per runtime@ExitCodePolicy the ExitCoder is found with errors.As, so one
// wrapped inside another error (fmt.Errorf("...: %w", coded)) is honoured.
func errorExitCode(err error) int {
	if err == nil {
		return 0
	}
	var ec ExitCoder
	if errors.As(err, &ec) {
		return ec.ErrorCode()
	}
	return 1
}

// Build resolves metadata, configures viper, builds the cobra command tree,
// and applies any registered extensions, then returns the constructed cobra
// root and viper instance to the caller. Use this when you want to compose
// Venom's output with additional cobra/viper logic, customise fang
// invocation, or own the execution loop entirely.
//
// Each call produces a fresh cobra tree and viper instance.
//
// If any extension returns a non-nil error, Build returns nil artifacts and
// the extension's error.
func (a *App) Build(fns ...interface{}) (*cobra.Command, *viper.Viper, error) {
	root, v, _, err := a.prepare(fns)
	if err != nil {
		return nil, nil, err
	}
	return root, v, nil
}

// run is the internal Execute implementation. It shares the preparation
// pipeline with Build and dispatches via fang.
func (a *App) run(ctx context.Context, fns []interface{}) error {
	root, _, version, err := a.prepare(fns)
	if err != nil {
		return err
	}

	fangOpts := []fang.Option{fang.WithVersion(version), fang.WithErrorHandler(renderDispatchError)}
	if err := fang.Execute(ctx, root, fangOpts...); err != nil {
		return dispatchError{err}
	}
	return nil
}

// prepare runs the App preparation pipeline shared by Execute and Build:
// resolve metadata, create a fresh viper instance, configure it, build the
// cobra command tree, set the version, wire flag binding for the executing
// command, and apply registered extensions in declaration order.
//
// Returns the cobra root, viper instance, resolved version string, and any
// error produced by metadata resolution, viper setup, or an extension
// callback. On error all returned artifacts are nil.
func (a *App) prepare(fns []interface{}) (*cobra.Command, *viper.Viper, string, error) {
	metas, err := resolveMetas(fns)
	if err != nil {
		return nil, nil, "", err
	}

	v := viper.New()
	if err := setupViper(&a.cfg, v); err != nil {
		return nil, nil, "", err
	}

	cfg := a.cfg                             // capture for closure
	params := newParamSource(&cfg, v, metas) // see parameters@ParameterSource
	reg := a.cfg.registry()
	root := buildCommandTreeLive(a.cfg.appName, metas, v, params.take, reg.liveHandle)
	configCmd, err := addConfigCommand(&a.cfg, root, v, metas)
	if err != nil {
		return nil, nil, "", err
	}

	version := effectiveVersion(a.cfg.version)
	root.Version = version

	// Bind viper to the executing command's flags just before each run.
	// settingsErr is set below; see settings@AppSettings.
	var settingsErr error
	var boundFlagKeys []string // config keys the previous dispatch bound flags to
	root.PersistentPreRunE = func(cmd *cobra.Command, args []string) error {
		// A reused tree must not expose a flag an earlier dispatch was given,
		// a secret included, through the shared viper instance: not to the
		// config command's report and not on the row of another command that
		// shares the flag name. See settings@ConfigParameterResolution.
		for _, key := range boundFlagKeys {
			_ = v.BindFlagValue(key, unboundFlagValue(key))
		}
		boundFlagKeys = bindCommandFlags(&cfg, v, cmd, metas)
		inConfig := inCommand(cmd, configCmd) // the config command reports load errors itself
		if !inConfig {
			if err := settingsRunError(cmd, settingsErr); err != nil {
				return err
			}
			if err := reg.liveRunError(metas, cmd); err != nil {
				return err // see parameters@LiveParameter::ERROR
			}
		}
		// Pinning also clears a pin left by an earlier dispatch of a reused
		// tree, so the config command lists current values.
		reg.pinLiveFlags(metas, cmd) // see parameters@LiveFlagPin
		if inConfig {
			return nil
		}
		params.resolve(cmd)
		return nil
	}

	if err := applyExtensions(a.cfg.extensions, root, v); err != nil {
		return nil, nil, "", err
	}
	if err := checkConfigCommand(root, configCmd); err != nil {
		return nil, nil, "", err
	}

	if settingsErr, err = loadAppSettings(&a.cfg, v, metas); err != nil {
		return nil, nil, "", err
	}

	return root, v, version, nil
}

// Execute is the simplest entry point: it derives defaults from the binary name
// and runs the CLI. On error it prints to stderr and calls os.Exit(1).
func Execute(fns ...interface{}) {
	New().Execute(fns...)
}

// defaultConfig returns an appConfig with sensible defaults.
func defaultConfig() appConfig {
	name := "app"
	if len(os.Args) > 0 {
		name = filepath.Base(os.Args[0])
	}
	return appConfig{
		appName: name,
	}
}

// resolveMetas looks up FuncMeta for each function value.
func resolveMetas(fns []interface{}) ([]*FuncMeta, error) {
	metas := make([]*FuncMeta, 0, len(fns))
	for _, fn := range fns {
		m, err := lookupMeta(fn)
		if err != nil {
			return nil, err
		}
		metas = append(metas, m)
	}
	// Two functions at one command path would leave the second unreachable;
	// see the duplicate_command_path error in runtime@AppPreparation.
	seen := make(map[string]*FuncMeta, len(metas))
	for _, m := range metas {
		path := strings.Join(m.CommandPath, " ")
		if prev, ok := seen[path]; ok {
			return nil, fmt.Errorf("venom: functions %s and %s both map to command %q", prev.FullName, m.FullName, path)
		}
		seen[path] = m
	}
	return metas, nil
}
