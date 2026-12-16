package venom

import (
	"encoding"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"unicode"
	"unicode/utf8"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// configCommandAnnotation marks the built-in config command so ConfigCommand
// can find it under whatever name WithConfigCommand gave it.
const configCommandAnnotation = "venom.config-command"

// WithConfigCommand adds a built-in, read-only config command to the root of
// every command tree Execute or Build prepares. An empty name means "config";
// any other name is trimmed of surrounding white space and must then be a
// single command word (no white space or control characters, no leading
// hyphen), or preparation fails.
//
// The command lists settings and plain command parameters with their values
// and supplying layers (bare config and config list), shows a setting or
// matching parameters with all of their names (config get KEY), and checks a
// candidate setting value without applying it (config
// check KEY VALUE). Each takes --json. It is exempt from a deferred settings
// load error, so it works while a bad value is being debugged.
//
// The command exists before WithCobra extensions run; find it with
// ConfigCommand and add your own subcommands, such as one that writes to your
// store:
//
//	venom.WithCobra(func(root *cobra.Command) error {
//		venom.ConfigCommand(root).AddCommand(setCmd)
//		return nil
//	})
//
// Preparation fails when the name equals another top-level command's name or
// alias.
// It implements settings@ConfigCommand.
func WithConfigCommand(name string) Option {
	return func(cfg *appConfig) {
		if name == "" {
			name = "config"
		}
		cfg.settings.configCommand = name
	}
}

// ConfigCommand returns the built-in config command among root's direct
// children, or nil when root has none.
func ConfigCommand(root *cobra.Command) *cobra.Command {
	if root == nil {
		return nil
	}
	for _, c := range root.Commands() {
		if _, ok := c.Annotations[configCommandAnnotation]; ok {
			return c
		}
	}
	return nil
}

func configCollision(name string) error {
	return fmt.Errorf("venom: config command %q collides with an existing command", name)
}

func configNameInvalid(name string) error {
	return fmt.Errorf("venom: config command name %q is not a single command word", name)
}

// configCommandName returns the effective name WithConfigCommand's name gives
// the command: trimmed, and a single word cobra can dispatch to.
func configCommandName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" || strings.HasPrefix(name, "-") || strings.IndexFunc(name, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}) >= 0 {
		return "", configNameInvalid(raw)
	}
	return name, nil
}

// claimsName reports whether another of root's direct children has name as
// its name or one of its aliases; cobra dispatches to the first such match.
func claimsName(root, except *cobra.Command, name string) bool {
	for _, c := range root.Commands() {
		if c != except && (c.Name() == name || c.HasAlias(name)) {
			return true
		}
	}
	return false
}

// addConfigCommand adds the built-in config command to root when the App
// asked for one, returning it (nil when not asked for). bound is the record
// of the flags the root PersistentPreRunE binds on v, which the report masks.
func addConfigCommand(cfg *appConfig, root *cobra.Command, v *viper.Viper, metas []*FuncMeta, bound *flagBindings) (*cobra.Command, error) {
	if cfg.settings.configCommand == "" {
		return nil, nil
	}
	name, err := configCommandName(cfg.settings.configCommand)
	if err != nil {
		return nil, err
	}
	if deferredLoadExempt[name] || claimsName(root, nil, name) {
		return nil, configCollision(name)
	}
	cc := &configCmd{cfg: *cfg, v: v, metas: metas, bound: bound}
	cmd := cc.command(name)
	root.AddCommand(cmd)
	return cmd, nil
}

// checkConfigCommand fails when, after extensions, another top-level command
// has the built-in config command's name as its name or an alias.
func checkConfigCommand(root, cmd *cobra.Command) error {
	if cmd == nil || cmd.Parent() != root {
		return nil
	}
	if claimsName(root, cmd, cmd.Name()) {
		return configCollision(cmd.Name())
	}
	return nil
}

// inCommand reports whether cmd is target or one of its descendants.
func inCommand(cmd, target *cobra.Command) bool {
	if target == nil {
		return false
	}
	for c := cmd; c != nil; c = c.Parent() {
		if c == target {
			return true
		}
	}
	return false
}

type configCmd struct {
	cfg   appConfig
	v     *viper.Viper
	metas []*FuncMeta
	bound *flagBindings // flags bound on v; masked while parameterInfos reads v
}

func (cc *configCmd) command(name string) *cobra.Command {
	var listJSON bool
	root := &cobra.Command{
		Use:         name,
		Short:       "show settings and parameters, their values and where they came from",
		Args:        withJSONReset(cobra.NoArgs),
		Annotations: map[string]string{configCommandAnnotation: "true"},
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true // a runtime error is not a usage error
			defer resetJSONFlag(cmd)
			return cc.list(cmd.OutOrStdout(), listJSON)
		},
	}
	root.Flags().BoolVar(&listJSON, "json", false, "write JSON")

	var subJSON bool
	list := &cobra.Command{
		Use:   "list",
		Short: "list settings and parameters, their values and where they came from",
		Args:  withJSONReset(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true // a runtime error is not a usage error
			defer resetJSONFlag(cmd)
			return cc.list(cmd.OutOrStdout(), subJSON)
		},
	}
	list.Flags().BoolVar(&subJSON, "json", false, "write JSON")

	var getJSON bool
	get := &cobra.Command{
		Use:   "get KEY",
		Short: "show a setting or matching parameters with their names in every layer",
		Args:  withJSONReset(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true // a runtime error is not a usage error
			defer resetJSONFlag(cmd)
			return cc.get(cmd.OutOrStdout(), args[0], getJSON)
		},
	}
	get.Flags().BoolVar(&getJSON, "json", false, "write JSON")

	var checkJSON bool
	check := &cobra.Command{
		Use:   "check KEY VALUE",
		Short: "check whether a value is acceptable for a setting, without applying it",
		Args:  withJSONReset(cobra.ExactArgs(2)),
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true // a runtime error is not a usage error
			defer resetJSONFlag(cmd)
			return cc.check(cmd.OutOrStdout(), args[0], args[1], checkJSON)
		},
	}
	check.Flags().BoolVar(&checkJSON, "json", false, "write JSON")

	root.AddCommand(list, get, check)
	return root
}

// withJSONReset wraps an Args validator so a rejected argument count also
// clears --json before Cobra aborts without running RunE.
func withJSONReset(check cobra.PositionalArgs) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if err := check(cmd, args); err != nil {
			resetJSONFlag(cmd)
			return err
		}
		return nil
	}
}

// resetJSONFlag clears cmd's --json flag once cmd has run with it. Cobra
// keeps a parsed flag's value and changed mark on its command, so without
// this a Build root that is dispatched more than once would write JSON for
// every later dispatch of cmd, given --json or not.
func resetJSONFlag(cmd *cobra.Command) {
	if f := cmd.Flags().Lookup("json"); f != nil && f.Changed {
		_ = f.Value.Set("false")
		f.Changed = false
	}
}

func (cc *configCmd) registry() *Settings {
	if r := cc.cfg.settings.registry; r != nil {
		return r
	}
	return defaultSettings
}

// infos returns List with the environment name and source key derived under
// this App's configuration, so they are right even when the load failed
// before it could rename the settings.
func (cc *configCmd) infos() []SettingInfo {
	reg := cc.registry()
	prefix := envPrefixFor(&cc.cfg)
	list := reg.List()
	reg.mu.Lock()
	defer reg.mu.Unlock()
	for i := range list {
		if e, ok := reg.entries[list[i].Key]; ok {
			b := e.base()
			list[i].Env = b.envNameFor(prefix)
			list[i].SourceKey = b.sourceKeyFor(cc.cfg.appName, cc.cfg.settings.sourcePrefix)
		}
	}
	return list
}

// lookupInfo finds KEY as a full setting key first, then as a source key.
func lookupInfo(infos []SettingInfo, key string) (SettingInfo, bool) {
	for _, in := range infos {
		if in.Key == key {
			return in, true
		}
	}
	for _, in := range infos {
		if in.SourceKey == key {
			return in, true
		}
	}
	return SettingInfo{}, false
}

type configHeader struct {
	ConfigFile  string   `json:"config_file"`
	ConfigName  string   `json:"config_name"`
	SearchPaths []string `json:"search_paths"`
	LoadError   *string  `json:"load_error"`
}

type configSetting struct {
	Key         string `json:"key"`
	Env         string `json:"env"`
	ConfigKey   string `json:"config_key"`
	SourceKey   string `json:"source_key"`
	Type        string `json:"type"`
	Description string `json:"description"`
	Default     any    `json:"default"`
	Value       any    `json:"value"`
	Layer       Layer  `json:"layer"`
	Secret      bool   `json:"secret"`
}

type configCheckResult struct {
	Key   string `json:"key"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

// header reports the config name and search paths venom configured
// (WithConfigName, WithConfigPaths or their defaults) and the file viper
// actually read. Viper has no getter for its search paths, so a directory an
// extension adds to viper directly is not listed.
func (cc *configCmd) header() configHeader {
	h := configHeader{
		ConfigFile:  cc.v.ConfigFileUsed(),
		ConfigName:  cc.cfg.configName,
		SearchPaths: cc.cfg.configPaths,
	}
	if h.ConfigName == "" {
		h.ConfigName = "." + cc.cfg.appName
	}
	if len(h.SearchPaths) == 0 {
		h.SearchPaths = []string{".", "$HOME"}
	}
	if err := cc.registry().Err(); err != nil {
		msg := err.Error()
		h.LoadError = &msg
	}
	return h
}

func (h configHeader) writeText(w io.Writer) {
	if h.ConfigFile != "" {
		fmt.Fprintf(w, "Config file: %s\n", h.ConfigFile)
	} else {
		fmt.Fprintln(w, "Config file: none found")
	}
	fmt.Fprintf(w, "Search paths: %s (config name %s)\n", strings.Join(h.SearchPaths, ", "), h.ConfigName)
	if h.LoadError != nil {
		fmt.Fprintf(w, "Load error: %s\n", *h.LoadError)
	}
	fmt.Fprintln(w)
}

func toConfigSetting(in SettingInfo) configSetting {
	return configSetting{
		Key:         in.Key,
		Env:         in.Env,
		ConfigKey:   in.ConfigKey,
		SourceKey:   in.SourceKey,
		Type:        in.Type,
		Description: in.Desc,
		Default:     jsonValue(in.Default),
		Value:       jsonValue(in.Value),
		Layer:       in.Layer,
		Secret:      in.Secret,
	}
}

func (cc *configCmd) list(w io.Writer, asJSON bool) error {
	h := cc.header()
	infos := cc.infos()
	params := cc.parameterInfos("", false)
	if asJSON {
		settings := make([]configSetting, 0, len(infos))
		for _, in := range infos {
			settings = append(settings, toConfigSetting(in))
		}
		return writeJSON(w, struct {
			configHeader
			Settings   []configSetting   `json:"settings"`
			Parameters []configParameter `json:"parameters"`
		}{h, settings, configParameters(params)})
	}
	h.writeText(w)
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	if len(params) == 0 {
		// No plain parameter: the settings table, with no COMMAND column
		// (settings@ConfigTextOutput).
		fmt.Fprintln(tw, "KEY\tVALUE\tFROM\tENV\tDESCRIPTION")
		for _, in := range infos {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", textCell(in.Key), textValue(in.Value), textCell(string(in.Layer)), textCell(in.Env), textCell(in.Desc))
		}
		return tw.Flush()
	}
	fmt.Fprintln(tw, "KEY\tVALUE\tFROM\tENV\tCOMMAND\tDESCRIPTION")
	rows := make([]configParameterInfo, 0, len(infos)+len(params))
	for _, in := range infos {
		rows = append(rows, configParameterInfo{SettingInfo: in})
	}
	rows = append(rows, params...)
	sortParameterInfos(rows)
	for _, in := range rows {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", textCell(in.Key), textValue(in.Value), textCell(string(in.Layer)), textCell(in.Env), textCell(in.Command), textCell(in.Desc))
	}
	return tw.Flush()
}

func (cc *configCmd) get(w io.Writer, key string, asJSON bool) error {
	in, ok := lookupInfo(cc.infos(), key)
	if !ok {
		return cc.getParameters(w, key, asJSON)
	}
	h := cc.header()
	if asJSON {
		return writeJSON(w, struct {
			configHeader
			Setting configSetting `json:"setting"`
		}{h, toConfigSetting(in)})
	}
	h.writeText(w)
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, row := range [][2]string{
		{"Key", textCell(in.Key)},
		{"Env", textCell(in.Env)},
		{"Config key", textCell(in.ConfigKey)},
		{"Source key", textCell(in.SourceKey)},
		{"Type", textCell(in.Type)},
		{"Description", textCell(in.Desc)},
		{"Default", textValue(in.Default)},
		{"Value", textValue(in.Value)},
		{"From", textCell(string(in.Layer))},
		{"Secret", fmt.Sprint(in.Secret)},
	} {
		fmt.Fprintf(tw, "%s\t%s\n", row[0], row[1])
	}
	return tw.Flush()
}

func (cc *configCmd) check(w io.Writer, key, value string, asJSON bool) error {
	res := configCheckResult{Key: key}
	var err error
	if in, ok := lookupInfo(cc.infos(), key); ok {
		// Check by the full key, never by a source key the registry may still
		// hold from before a failed load.
		res.Key = in.Key
		err = cc.registry().Check(res.Key, value)
	} else {
		err = fmt.Errorf("%w %q", ErrUnknownSetting, key)
	}
	if err != nil {
		res.Error = err.Error()
	} else {
		res.OK = true
	}
	if asJSON {
		if werr := writeJSON(w, res); werr != nil {
			return errors.Join(err, werr)
		}
		return err
	}
	if err != nil {
		return err
	}
	_, werr := fmt.Fprintf(w, "%s: value accepted\n", res.Key)
	return werr
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// textValue formats a value for the text report by settings@ConfigValueFormat.
func textValue(v any) string {
	if s, ok := v.(string); ok && s == "" {
		return `""`
	}
	return textCell(fmt.Sprint(v))
}

// textCell keeps a text report cell on one line by settings@ConfigValueFormat:
// a text holding a tab, newline, escape or other rune strconv.IsPrint rejects,
// or invalid UTF-8, is written quoted with Go escapes; any other is unchanged.
func textCell(s string) string {
	if !utf8.ValidString(s) || strings.IndexFunc(s, func(r rune) bool { return !strconv.IsPrint(r) }) >= 0 {
		return strconv.Quote(s)
	}
	return s
}

// jsonValue prepares a value for the JSON report by settings@ConfigValueFormat.
func jsonValue(v any) any {
	if v == nil {
		return nil
	}
	if rv := reflect.ValueOf(v); rv.Kind() == reflect.Pointer && rv.IsNil() {
		return nil // a nil *T whose String method would dereference it
	}
	switch x := v.(type) {
	case json.Marshaler, encoding.TextMarshaler:
		return x
	case fmt.Stringer:
		return x.String()
	}
	if _, err := json.Marshal(v); err != nil {
		return fmt.Sprint(v)
	}
	return v
}

// configParameterInfo keeps typed values until the output format is selected.
// Command comes from registered metadata, independently of cobra extensions.
type configParameterInfo struct {
	SettingInfo
	Command string
}

// configParameter is the JSON form of a plain parameter row. Its fields are
// declared in the order settings@ConfigJSONOutput lists the members, command
// after key, which is the order encoding/json writes them in.
type configParameter struct {
	Key         string `json:"key"`
	Command     string `json:"command"`
	Env         string `json:"env"`
	ConfigKey   string `json:"config_key"`
	SourceKey   string `json:"source_key"`
	Type        string `json:"type"`
	Description string `json:"description"`
	Default     any    `json:"default"`
	Value       any    `json:"value"`
	Layer       Layer  `json:"layer"`
	Secret      bool   `json:"secret"`
}

func configParameters(infos []configParameterInfo) []configParameter {
	rows := make([]configParameter, 0, len(infos))
	for _, in := range infos {
		rows = append(rows, configParameter{
			Key:         in.Key,
			Command:     in.Command,
			Env:         in.Env,
			ConfigKey:   in.ConfigKey,
			SourceKey:   in.SourceKey,
			Type:        in.Type,
			Description: in.Desc,
			Default:     jsonValue(in.Default),
			Value:       jsonValue(in.Value),
			Layer:       in.Layer,
			Secret:      in.Secret,
		})
	}
	return rows
}

func sortParameterInfos(infos []configParameterInfo) {
	sort.SliceStable(infos, func(i, j int) bool {
		if infos[i].Key != infos[j].Key {
			return infos[i].Key < infos[j].Key
		}
		return infos[i].Command < infos[j].Command
	})
}

// parameterInfos implements settings@ConfigParameterFields and resolves only
// the selected parameters, so the Source is never asked for a parameter KEY
// does not name. Full parameter keys take precedence over source keys.
//
// While it runs, the flags earlier dispatches of a reused tree were given are
// masked on the viper instance, which holds its own flag bindings again when
// it returns (settings@ConfigParameterResolution). The masking is done here
// and not in the root PersistentPreRunE, which cobra skips when an extension
// gives the config command a persistent pre-run hook of its own.
func (cc *configCmd) parameterInfos(key string, filter bool) []configParameterInfo {
	defer cc.bound.maskChanged(cc.v)()
	matchKey := false
	if filter {
		for _, meta := range cc.metas {
			for _, p := range meta.Params {
				if !p.Live && paramConverter(p.Type) != nil && p.FlagName == key {
					matchKey = true
				}
			}
		}
	}
	infos := make([]configParameterInfo, 0)
	prefix := envPrefixFor(&cc.cfg)
	for _, meta := range cc.metas {
		for _, p := range meta.Params {
			if p.Live || paramConverter(p.Type) == nil {
				continue
			}
			sourceKey := paramSourceKey(&cc.cfg, p.FlagName)
			if filter && ((matchKey && p.FlagName != key) || (!matchKey && sourceKey != key)) {
				continue
			}
			def, _ := paramDefault(p.Type, p.Default)
			in := configParameterInfo{
				SettingInfo: SettingInfo{
					Key: p.FlagName, Env: flagToEnvVar(prefix, p.FlagName),
					ConfigKey: flagToConfigKey(p.FlagName), SourceKey: sourceKey,
					Type: p.Type, Desc: p.Desc, Default: nonNilStrings(def), Secret: p.Secret,
				},
				Command: strings.Join(meta.CommandPath, " "),
			}
			in.Value, in.Layer = cc.parameterValue(p, in.SettingInfo)
			in.Value = nonNilStrings(in.Value)
			b := settingBase{secret: p.Secret, typeName: p.Type}
			in.Default, in.Value = b.redact(in.Default), b.redact(in.Value)
			infos = append(infos, in)
		}
	}
	sortParameterInfos(infos)
	return infos
}

// nonNilStrings returns an empty non-nil slice in place of a nil []string and
// any other value as it is, so a []string default or value that holds no
// element is reported [], and never null in JSON, whichever layer supplied it
// (settings@ConfigParameterResolution).
func nonNilStrings(v any) any {
	if s, ok := v.([]string); ok && s == nil {
		return []string{}
	}
	return v
}

// parameterValue implements the steps of settings@ConfigParameterResolution:
// the value and layer the parameter's own command would resolve right now on
// a freshly prepared tree, minus the flag layer, which the config command is
// never given. It keeps no Source value, logs no rejected one and sets no
// viper value.
//
// Viper is asked for a value only where it reports the key set, so a row is
// never nil, whatever a WithViper extension changed on the instance. Its
// public API does not tell which layer supplied a value; the cases in which
// the row therefore differs from a dispatch are listed in that design.
func (cc *configCmd) parameterValue(p ParamMeta, in SettingInfo) (any, Layer) {
	key := in.ConfigKey
	allowEmpty := cc.cfg.settings.allowEmptyEnv
	// The AutomaticEnv name takes the prefix viper holds, which a WithViper
	// extension may have changed; the bound name is the one a dispatch binds.
	autoVal, hasAuto := viperAutoEnvValue(cc.v.GetEnvPrefix(), key, allowEmpty)
	boundVal, hasBound := boundEnvValue(in.Env, allowEmpty)
	if cc.v.IsSet(key) {
		raw := cc.v.Get(key)
		inCfg := cc.v.InConfig(key)
		switch {
		case hasAuto:
			// Step 1: viper reads the AutomaticEnv name itself, below a Set
			// only, so its value is the environment's unless a Set replaced it.
			layer := LayerViper
			if raw == any(autoVal) {
				layer = LayerEnv
			}
			return cc.viperParameterValue(p, key, raw), layer
		case hasBound && inCfg:
			// Step 2: the name a dispatch binds outranks the config file, which
			// supplies viper's value until that name is bound.
			return convertParameterEnvValue(p.Type, boundVal), LayerEnv
		default:
			// Step 3: a Set, SetDefault or BindEnv of an extension or embedder,
			// or the config file.
			layer := LayerViper
			if hasBound && raw == any(boundVal) {
				layer = LayerEnv
			} else if inCfg {
				layer = LayerConfig
			}
			return cc.viperParameterValue(p, key, raw), layer
		}
	}
	if hasBound {
		// Step 4: the name a dispatch binds, read here without binding it.
		return convertParameterEnvValue(p.Type, boundVal), LayerEnv
	}
	if src := cc.cfg.settings.source; src != nil {
		// Step 5: Lookup is called here only, for a parameter no environment
		// variable and no viper value resolves.
		if raw, ok := src.Lookup(in.SourceKey); ok {
			if value, err := paramConverter(p.Type)(raw); err == nil {
				return value, LayerSource
			}
			// A rejected value counts as absent, as at dispatch, but without
			// a warning: only dispatch warns (parameters@ParameterSource).
		}
	}
	return in.Default, LayerDefault // step 6
}

// boundEnvValue returns the text of the environment variable a dispatch binds
// to a parameter's config key (runtime@FlagBindingProcedure): envName alone,
// with "-" read as "_" as setupViper's key replacer reads it, honouring the
// WithAllowEmptyEnv policy. Unlike viperEnvValue it never tries the
// AutomaticEnv name, which parameterValue reads under the prefix viper holds.
func boundEnvValue(envName string, allowEmpty bool) (string, bool) {
	if val, ok := os.LookupEnv(strings.ReplaceAll(envName, "-", "_")); ok && (val != "" || allowEmpty) {
		return val, true
	}
	return "", false
}

// viperParameterValue is the read a command performs for a parameter whose
// config key viper holds a value for (parameters@FlagValueResolution): viper's
// getters for string and []string, the strict conversion of raw, viper's raw
// value, for every other type. A raw value that does not convert is returned
// as it is, so the report stays usable while only the command itself rejects
// the value.
func (cc *configCmd) viperParameterValue(p ParamMeta, configKey string, raw any) any {
	switch p.Type {
	case "string":
		return cc.v.GetString(configKey)
	case "[]string":
		return cc.v.GetStringSlice(configKey)
	}
	if s, ok := raw.(string); ok && strings.TrimSpace(s) == "" {
		zero, _ := zeroForType(p.Type) // empty text, set under WithAllowEmptyEnv
		return zero
	}
	if value, err := paramConverter(p.Type)(raw); err == nil {
		return value
	}
	return raw // keep a malformed value visible for diagnosis
}

// convertParameterEnvValue is the value a command would receive from the text
// of an environment variable read under its bound name: the text as it is for
// string, split on white space as viper's string-slice getter splits it for
// []string, and converted strictly for every other type.
func convertParameterEnvValue(typeName, envVal string) any {
	switch typeName {
	case "string":
		return envVal
	case "[]string":
		return strings.Fields(envVal)
	default:
		if strings.TrimSpace(envVal) == "" {
			zero, _ := zeroForType(typeName)
			return zero
		}
		if value, err := paramConverter(typeName)(envVal); err == nil {
			return value
		}
		return envVal // keep a malformed value visible for diagnosis
	}
}

func (cc *configCmd) getParameters(w io.Writer, key string, asJSON bool) error {
	infos := cc.parameterInfos(key, true)
	if len(infos) == 0 {
		return fmt.Errorf("%w %q", ErrUnknownSetting, key)
	}
	h := cc.header()
	if asJSON {
		return writeJSON(w, struct {
			configHeader
			Parameters []configParameter `json:"parameters"`
		}{h, configParameters(infos)})
	}
	h.writeText(w)
	for i, in := range infos {
		if i > 0 {
			fmt.Fprintln(w)
		}
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		for _, row := range [][2]string{
			{"Key", textCell(in.Key)},
			{"Command", textCell(in.Command)},
			{"Env", textCell(in.Env)},
			{"Config key", textCell(in.ConfigKey)},
			{"Source key", textCell(in.SourceKey)},
			{"Type", textCell(in.Type)},
			{"Description", textCell(in.Desc)},
			{"Default", textValue(in.Default)},
			{"Value", textValue(in.Value)},
			{"From", textCell(string(in.Layer))},
			{"Secret", fmt.Sprint(in.Secret)},
		} {
			fmt.Fprintf(tw, "%s\t%s\n", row[0], row[1])
		}
		if err := tw.Flush(); err != nil {
			return err
		}
	}
	return nil
}
