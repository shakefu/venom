package venom

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// liveDecl records how a live parameter declared its setting, so a second
// declaration of the same name can be compared with it. See
// parameters@LiveParameterDeclaration.
type liveDecl struct {
	typ    string
	def    any
	desc   string
	secret bool
	owner  string // FullName of the first command that declared it
}

// differs names the first attribute in which d and o differ, or "".
func (d *liveDecl) differs(o *liveDecl) string {
	switch {
	case d.typ != o.typ:
		return "type"
	case !reflect.DeepEqual(d.def, o.def):
		return "default"
	case d.desc != o.desc:
		return "description"
	case d.secret != o.secret:
		return "secret"
	}
	return ""
}

// paramDefault converts a default annotation by the ParameterTypes
// flag_default entry for typ. ok is false for a type outside ParameterTypes.
func paramDefault(typ, text string) (val any, ok bool) {
	switch typ {
	case "string":
		return text, true
	case "int":
		n, _ := strconv.Atoi(text)
		return n, true
	case "int64":
		n, _ := strconv.ParseInt(text, 10, 64)
		return n, true
	case "float64":
		f, _ := strconv.ParseFloat(text, 64)
		return f, true
	case "bool":
		return text == "true", true
	case "[]string":
		return []string(nil), true
	case "time.Duration":
		var d time.Duration
		if text != "" {
			d, _ = time.ParseDuration(text)
		}
		return d, true
	}
	return nil, false
}

// newLiveEntry builds the typed setting of a live parameter. ok is false when
// typ has no built-in conversion.
func newLiveEntry(reg *Settings, key string, d *liveDecl) (settingEntry, bool) {
	switch d.typ {
	case "string":
		return newLiveSetting(reg, key, d, d.def.(string)), true
	case "bool":
		return newLiveSetting(reg, key, d, d.def.(bool)), true
	case "int":
		return newLiveSetting(reg, key, d, d.def.(int)), true
	case "int64":
		return newLiveSetting(reg, key, d, d.def.(int64)), true
	case "float64":
		return newLiveSetting(reg, key, d, d.def.(float64)), true
	case "time.Duration":
		return newLiveSetting(reg, key, d, d.def.(time.Duration)), true
	case "[]string":
		return newLiveSetting(reg, key, d, d.def.([]string)), true
	}
	return nil, false
}

func newLiveSetting[T any](reg *Settings, key string, d *liveDecl, def T) *Setting[T] {
	parse, _ := builtinConverter[T]()
	st := newSetting(reg, key, SettingSpec[T]{Default: def, Desc: d.desc, Secret: d.secret}, parse)
	st.live = d
	return st
}

// declareLiveParams implements parameters@LiveParameterDeclaration: it adds a
// setting for every live parameter of metas to reg and returns the keys it
// added. The caller holds reg.loadMu. On error nothing is added.
func declareLiveParams(reg *Settings, metas []*FuncMeta) ([]string, error) {
	plain := map[string]string{} // flag name → FullName of a command with a plain parameter
	for _, m := range metas {
		for _, p := range m.Params {
			if _, seen := plain[p.FlagName]; !p.Live && !seen {
				plain[p.FlagName] = m.FullName
			}
		}
	}

	reg.mu.Lock()
	defer reg.mu.Unlock()
	pending := map[string]settingEntry{}
	var order []string
	for _, m := range metas {
		for _, p := range m.Params {
			if !p.Live {
				continue
			}
			key := p.FlagName
			def, ok := paramDefault(p.Type, p.Default)
			if !ok {
				return nil, fmt.Errorf("venom: live parameter %q of %s: unsupported type %q", key, m.FullName, p.Type)
			}
			if other, ok := plain[key]; ok {
				return nil, fmt.Errorf("venom: flag %q is a live parameter of %s and a plain parameter of %s: one declaration per name", key, m.FullName, other)
			}
			d := &liveDecl{typ: p.Type, def: def, desc: p.Desc, secret: p.Secret, owner: m.FullName}
			existing, ok := pending[key]
			if !ok {
				existing, ok = reg.entries[key]
			}
			if ok {
				ld := existing.base().live
				if ld == nil {
					return nil, fmt.Errorf("venom: live parameter %q of %s collides with setting %q: one declaration per name", key, m.FullName, key)
				}
				if attr := ld.differs(d); attr != "" {
					return nil, fmt.Errorf("venom: live parameter %q of %s: %s differs from its declaration by %s", key, m.FullName, attr, ld.owner)
				}
				continue // identical: one shared setting
			}
			if !settingKeyRE.MatchString(key) {
				return nil, fmt.Errorf("venom: live parameter %q of %s: invalid setting key %q", key, m.FullName, key)
			}
			e, ok := newLiveEntry(reg, key, d)
			if !ok {
				return nil, fmt.Errorf("venom: live parameter %q of %s: unsupported type %q", key, m.FullName, p.Type)
			}
			if err := reg.checkNewLocked(e, pending); err != nil {
				return nil, fmt.Errorf("venom: live parameter %q of %s: %s", key, m.FullName, strings.TrimPrefix(err.Error(), "venom: "))
			}
			pending[key] = e
			order = append(order, key)
		}
	}
	for _, key := range order {
		e := pending[key]
		reg.entries[key] = e
		reg.nameLocked(e)
	}
	return order, nil
}

// removeEntries undoes declareLiveParams when preparation fails afterwards.
func (s *Settings) removeEntries(keys []string) {
	if len(keys) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	gone := map[settingEntry]bool{}
	for _, k := range keys {
		if e, ok := s.entries[k]; ok {
			gone[e] = true
			delete(s.entries, k)
		}
	}
	for sk, es := range s.bySource {
		kept := es[:0]
		for _, e := range es {
			if !gone[e] {
				kept = append(kept, e)
			}
		}
		if len(kept) == 0 {
			delete(s.bySource, sk)
		} else {
			s.bySource[sk] = kept
		}
	}
}

// liveHandle returns the setting a live parameter declared on s.
func (s *Settings) liveHandle(flag string) (settingEntry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.entries[flag]
	if !ok || e.base().live == nil {
		return nil, false
	}
	return e, true
}

// pinLiveFlags implements parameters@LiveFlagPin for the executing command.
func (s *Settings) pinLiveFlags(metas []*FuncMeta, cmd *cobra.Command) {
	meta := metaForCommand(cmd, metas)
	s.mu.Lock()
	var changed []settingEntry
	mark := func(e settingEntry) {
		for _, c := range changed {
			if c == e {
				return
			}
		}
		changed = append(changed, e)
	}
	for _, m := range metas {
		for _, p := range m.Params {
			if !p.Live {
				continue
			}
			if e, ok := s.entries[p.FlagName]; ok && e.base().live != nil && e.base().flagPin != nil {
				e.base().flagPin = nil
				mark(e)
			}
		}
	}
	if meta != nil {
		for _, p := range meta.Params {
			if !p.Live {
				continue
			}
			e, ok := s.entries[p.FlagName]
			f := cmd.Flags().Lookup(p.FlagName)
			if !ok || e.base().live == nil || f == nil || !f.Changed {
				continue
			}
			val, ok := flagValue(cmd.Flags(), p)
			if !ok {
				continue
			}
			e.base().flagPin = &staticVal{value: val, layer: LayerFlag}
			mark(e)
		}
	}
	var pending []func()
	for _, e := range changed {
		if f := s.resolveLocked(e); f != nil {
			pending = append(pending, f)
		}
	}
	s.unlockAndNotify(pending)
}

// flagValue reads a parsed flag with the pflag getter for its type.
func flagValue(fs *pflag.FlagSet, p ParamMeta) (any, bool) {
	var (
		v   any
		err error
	)
	switch p.Type {
	case "string":
		v, err = fs.GetString(p.FlagName)
	case "bool":
		v, err = fs.GetBool(p.FlagName)
	case "int":
		v, err = fs.GetInt(p.FlagName)
	case "int64":
		v, err = fs.GetInt64(p.FlagName)
	case "float64":
		v, err = fs.GetFloat64(p.FlagName)
	case "time.Duration":
		v, err = fs.GetDuration(p.FlagName)
	case "[]string":
		v, err = fs.GetStringSlice(p.FlagName)
	default:
		return nil, false
	}
	return v, err == nil
}
