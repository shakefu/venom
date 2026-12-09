package venom

import (
	"context"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// sourcedValues returns the Source values kept for the executing command's
// current dispatch, keyed by config key (see parameters@ParameterSource), or
// nil when none were kept.
type sourcedValues func(cmd *cobra.Command) map[string]any

// buildCommandTree creates a root cobra.Command and attaches a sub-command for
// each FuncMeta at the appropriate depth in the tree. Each sub-command's RunE
// closure captures v so flag values are resolved from the given viper instance
// at execution time, sourced (which may be nil) for Source values.
func buildCommandTree(appName string, metas []*FuncMeta, v *viper.Viper, sourced sourcedValues) *cobra.Command {
	return buildCommandTreeLive(appName, metas, v, sourced, nil)
}

// liveLookup returns the setting handle a live parameter declared, by flag
// name. See parameters@LiveParameter.
type liveLookup func(flag string) (settingEntry, bool)

// buildCommandTreeLive is buildCommandTree whose commands find the handles
// of their live parameters through live.
func buildCommandTreeLive(appName string, metas []*FuncMeta, v *viper.Viper, sourced sourcedValues, live liveLookup) *cobra.Command {
	root := &cobra.Command{
		Use: appName,
	}

	for _, meta := range metas {
		cmd := buildCommandLive(meta, v, sourced, live)
		attachCommand(root, meta.CommandPath, cmd)
	}

	return root
}

// funcAnnotation marks an executable command with the FullName of the
// function it runs, so the executing command's metadata is found even when
// two registered functions share a command path.
const funcAnnotation = "venom.func"

// metaForCommand returns the metadata of the function cmd runs: the one its
// funcAnnotation names, else the first with cmd's command path.
func metaForCommand(cmd *cobra.Command, metas []*FuncMeta) *FuncMeta {
	if name, ok := cmd.Annotations[funcAnnotation]; ok {
		for _, m := range metas {
			if m.FullName == name {
				return m
			}
		}
	}
	cmdPath := buildCommandPath(cmd)
	for _, m := range metas {
		if pathsEqual(m.CommandPath, cmdPath) {
			return m
		}
	}
	return nil
}

// buildCommand creates a single cobra.Command from a FuncMeta. v is captured
// in the RunE closure so flag values resolve from the given viper instance.
func buildCommand(meta *FuncMeta, v *viper.Viper, sourced sourcedValues) *cobra.Command {
	return buildCommandLive(meta, v, sourced, nil)
}

func buildCommandLive(meta *FuncMeta, v *viper.Viper, sourced sourcedValues, live liveLookup) *cobra.Command {
	use := meta.CommandPath[len(meta.CommandPath)-1]
	for _, pa := range meta.PositionalArgs {
		switch pa.Cardinality {
		case ArgRequired:
			use += " <" + pa.Name + ">"
		case ArgOptional:
			use += " [" + pa.Name + "]"
		case ArgVariadic:
			use += " [" + pa.Name + "...]"
		}
	}

	cmd := &cobra.Command{
		Use:         use,
		Short:       meta.Description,
		RunE:        makeRunFuncLive(meta, v, sourced, live),
		Annotations: map[string]string{funcAnnotation: meta.FullName},
	}

	if len(meta.PositionalArgs) > 0 {
		cmd.Args = makeArgsValidator(meta.PositionalArgs)
	}

	for _, p := range meta.Params {
		registerFlag(cmd, p)
	}

	return cmd
}

// makeArgsValidator returns a cobra positional arg validator based on the
// declared positional args metadata.
func makeArgsValidator(posArgs []PositionalArgMeta) cobra.PositionalArgs {
	var requiredCount int
	var hasVariadic bool
	totalNonVariadic := 0

	for _, pa := range posArgs {
		switch pa.Cardinality {
		case ArgRequired:
			requiredCount++
			totalNonVariadic++
		case ArgOptional:
			totalNonVariadic++
		case ArgVariadic:
			hasVariadic = true
		}
	}

	if hasVariadic {
		return cobra.MinimumNArgs(requiredCount)
	}
	if totalNonVariadic > requiredCount {
		return cobra.RangeArgs(requiredCount, totalNonVariadic)
	}
	return cobra.ExactArgs(requiredCount)
}

// attachCommand implements runtime@CommandTree attachment. It walks (or
// creates) intermediate commands so that cmd is placed at the correct depth.
// For path ["init", "project"], an "init" parent is created if it does not
// already exist, and "project" is added as its child.
//
// When cmd's own path is already occupied by a placeholder (a descendant was
// registered first), cmd replaces the placeholder and adopts its children, so
// registration order does not change which commands are reachable.
func attachCommand(root *cobra.Command, path []string, cmd *cobra.Command) {
	parent := root

	// Walk all segments except the last one, creating placeholders as needed.
	for _, seg := range path[:len(path)-1] {
		found := findChild(parent, seg)
		if found == nil {
			found = &cobra.Command{
				Use: seg,
			}
			parent.AddCommand(found)
		}
		parent = found
	}

	// Merge into a placeholder occupying the final path. An executable
	// command of the same name is left alone: equal final paths are not
	// deduplicated.
	if existing := findChild(parent, path[len(path)-1]); existing != nil && !existing.Runnable() {
		children := existing.Commands()
		existing.RemoveCommand(children...)
		cmd.AddCommand(children...)
		parent.RemoveCommand(existing)
	}

	parent.AddCommand(cmd)
}

// findChild returns the first direct child of parent named name, or nil.
func findChild(parent *cobra.Command, name string) *cobra.Command {
	for _, child := range parent.Commands() {
		if child.Name() == name {
			return child
		}
	}
	return nil
}

// registerFlag adds a flag to cmd based on the parameter's type, with the
// default parameters@ParameterTypes derives from the annotation. A secret
// parameter's displayed default is redacted (parameters@FlagParameter).
func registerFlag(cmd *cobra.Command, p ParamMeta) {
	flags := cmd.Flags()
	def, ok := paramDefault(p.Type, p.Default)
	if !ok {
		return
	}

	switch p.Type {
	case "string":
		flags.StringP(p.FlagName, p.Short, def.(string), p.Desc)
	case "int":
		flags.IntP(p.FlagName, p.Short, def.(int), p.Desc)
	case "int64":
		flags.Int64P(p.FlagName, p.Short, def.(int64), p.Desc)
	case "float64":
		flags.Float64P(p.FlagName, p.Short, def.(float64), p.Desc)
	case "bool":
		flags.BoolP(p.FlagName, p.Short, def.(bool), p.Desc)
	case "[]string":
		flags.StringSliceP(p.FlagName, p.Short, def.([]string), p.Desc)
	case "time.Duration":
		flags.DurationP(p.FlagName, p.Short, def.(time.Duration), p.Desc)
	}

	if p.Secret && p.Default != "" {
		flags.Lookup(p.FlagName).DefValue = redactionMarker
	}
}

// makeRunFunc returns a RunE closure that reads flag values from the given
// viper instance and invokes the underlying function via reflection.
func makeRunFunc(meta *FuncMeta, v *viper.Viper, sourced sourcedValues) func(*cobra.Command, []string) error {
	return makeRunFuncLive(meta, v, sourced, nil)
}

// makeRunFuncLive is makeRunFunc that passes a live parameter the handle
// live returns for it (parameters@LiveParameter).
func makeRunFuncLive(meta *FuncMeta, v *viper.Viper, sourced sourcedValues, live liveLookup) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()
		if ctx == nil {
			ctx = context.Background()
		}
		var kept map[string]any
		if sourced != nil {
			kept = sourced(cmd)
		}

		// Build argument list: first arg is always context.Context.
		// fnArgs holds the context, then every flag value in Params order,
		// then every positional value; orderArgs puts them in signature order
		// before the call.
		fnArgs := make([]reflect.Value, 0, 1+len(meta.Params)+len(meta.PositionalArgs))
		fnArgs = append(fnArgs, reflect.ValueOf(ctx))

		for _, p := range meta.Params {
			key := flagToConfigKey(p.FlagName)
			var val interface{}

			sv, fromSource := kept[key]
			if fromSource && v.IsSet(key) {
				fromSource = false // a higher layer set it after resolution
			}
			switch {
			case p.Live:
				h, err := liveArg(cmd, p, live)
				if err != nil {
					return err
				}
				fnArgs = append(fnArgs, h)
				continue // the handle resolves itself; no viper read, no Source value kept
			case fromSource:
				val = sv // parameters@FlagValueResolution: Source below viper's set layers
			case p.Type == "string":
				val = v.GetString(key)
			case p.Type == "[]string":
				val = v.GetStringSlice(key)
			case strictParamType(p.Type):
				// parameters@FlagValueResolution: convert viper's raw value
				// strictly, as settings do, instead of viper's lenient cast.
				raw := v.Get(key)
				if s, ok := raw.(string); ok && strings.TrimSpace(s) == "" {
					val, _ = zeroForType(p.Type) // empty text, set under AllowEmptyEnv
					break
				}
				conv, err := paramConverter(p.Type)(raw)
				if err != nil {
					b := settingBase{secret: p.Secret, typeName: p.Type}
					return fmt.Errorf("venom: flag %q: %w", p.FlagName, b.redactErr(err))
				}
				val = conv
			default:
				return fmt.Errorf("unsupported parameter type %q for flag %q", p.Type, p.FlagName)
			}

			// Validate required flags. At this point viper has merged CLI
			// flags, environment variables, and config file values, so any
			// source satisfies the requirement.
			if p.Required && !cmd.Flags().Lookup(p.FlagName).Changed {
				if isZero(val) {
					return fmt.Errorf("required flag %q not set", p.FlagName)
				}
			}

			fnArgs = append(fnArgs, reflect.ValueOf(val))
		}

		// Validate and collect positional arguments.
		for _, pa := range meta.PositionalArgs {
			if pa.Cardinality == ArgRequired && pa.Position >= len(args) {
				return fmt.Errorf("required argument %q not provided", pa.Name)
			}
		}

		for _, pa := range meta.PositionalArgs {
			var val interface{}
			switch {
			case pa.Cardinality == ArgVariadic:
				if pa.Position < len(args) {
					val = args[pa.Position:]
				} else {
					val = []string{}
				}
			default:
				var ok bool
				if pa.Position < len(args) {
					val, ok = convertArg(args[pa.Position], pa.Type)
				} else if pa.Default != "" {
					val, ok = convertArg(pa.Default, pa.Type)
				} else {
					val, ok = zeroForType(pa.Type)
				}
				if !ok {
					return fmt.Errorf("unsupported parameter type %q for argument %q", pa.Type, pa.Name)
				}
			}
			fnArgs = append(fnArgs, reflect.ValueOf(val))
		}

		results := reflect.ValueOf(meta.Func).Call(orderArgs(meta, fnArgs))

		// The function is expected to return a single error value.
		if len(results) > 0 {
			last := results[len(results)-1]
			if !last.IsNil() {
				return last.Interface().(error)
			}
		}

		return nil
	}
}

// liveArg returns the setting handle live declared for the live parameter
// p (parameters@LiveParameter), after judging p by RequiredFlagPolicy: the
// flag was given, or the value some layer supplies is not zero.
func liveArg(cmd *cobra.Command, p ParamMeta, live liveLookup) (reflect.Value, error) {
	var h settingEntry
	ok := live != nil
	if ok {
		h, ok = live(p.FlagName)
	}
	if !ok {
		return reflect.Value{}, fmt.Errorf("venom: live parameter %q has no declared setting", p.FlagName)
	}
	if p.Required && !cmd.Flags().Lookup(p.FlagName).Changed && isZero(h.current()) {
		return reflect.Value{}, fmt.Errorf("required flag %q not set", p.FlagName)
	}
	return reflect.ValueOf(h), nil
}

// strictParamType reports whether a flag parameter of type typ is converted
// from viper's raw value by the settings@BuiltinConversions converter rather
// than a viper getter. See parameters@FlagValueResolution.
func strictParamType(typ string) bool {
	switch typ {
	case "int", "int64", "float64", "bool", "time.Duration":
		return true
	}
	return false
}

// isZero implements parameters@RequiredFlagPolicy's zero test: val is zero
// when it is nil, the zero value for its type, or a zero-length slice. Viper
// returns an allocated empty slice for an unset []string flag, so length, not
// nil-ness, decides whether a slice was supplied.
func isZero(val interface{}) bool {
	if val == nil {
		return true
	}
	rv := reflect.ValueOf(val)
	if rv.Kind() == reflect.Slice {
		return rv.Len() == 0
	}
	return rv.IsZero()
}

// convertArg converts a string argument to the given Go type, implementing
// the scalar text conversions of parameters@ParameterTypes. ok is false when
// typ is not a supported scalar positional type.
func convertArg(s string, typ string) (val interface{}, ok bool) {
	switch typ {
	case "string":
		return s, true
	case "int":
		v, _ := strconv.Atoi(s)
		return v, true
	case "int64":
		v, _ := strconv.ParseInt(s, 10, 64)
		return v, true
	case "float64":
		v, _ := strconv.ParseFloat(s, 64)
		return v, true
	case "bool":
		v, _ := strconv.ParseBool(s)
		return v, true
	case "time.Duration":
		v, _ := time.ParseDuration(s)
		return v, true
	default:
		return nil, false
	}
}

// zeroForType returns the zero value for the given Go type string. ok is
// false when typ is not a supported scalar positional type.
func zeroForType(typ string) (val interface{}, ok bool) {
	switch typ {
	case "string":
		return "", true
	case "int":
		return 0, true
	case "int64":
		return int64(0), true
	case "float64":
		return float64(0), true
	case "bool":
		return false, true
	case "time.Duration":
		return time.Duration(0), true
	default:
		return nil, false
	}
}

// orderArgs implements parameters@ArgumentOrder. args holds the context, then
// one value per flag parameter in Params order, then one per positional
// argument in PositionalArgs order. When the metadata records signature
// order, each value moves to the place its Index gives; otherwise args is
// returned as it is. Register has already checked the Index values.
func orderArgs(meta *FuncMeta, args []reflect.Value) []reflect.Value {
	indexes := make([]int, 0, len(args)-1)
	for _, p := range meta.Params {
		indexes = append(indexes, p.Index)
	}
	for _, a := range meta.PositionalArgs {
		indexes = append(indexes, a.Index)
	}
	if len(indexes) == 0 || indexes[0] == 0 {
		return args
	}
	ordered := make([]reflect.Value, len(args))
	ordered[0] = args[0]
	for i, index := range indexes {
		ordered[index] = args[i+1]
	}
	return ordered
}
