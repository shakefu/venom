package venom

import (
	"fmt"
	"reflect"
	"runtime"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
)

var (
	registry = map[string]*FuncMeta{}
	mu       sync.Mutex
)

// Register stores function metadata in the global registry, keyed by FullName.
// Called by generated init() code.
//
// Panics with the nil_metadata message from registry@RegistrationPanics when
// meta is nil, implementing registry@Register::ERROR.
func Register(meta *FuncMeta) {
	if meta == nil {
		panic("venom: Register called with a nil *FuncMeta")
	}
	validatePositionalArgs(meta)
	validateIndexes(meta)
	mu.Lock()
	defer mu.Unlock()
	registry[meta.FullName] = meta
}

// validateIndexes enforces registry@Register's bad_index check: the Index
// values of a function's flag and positional metadata are either all zero or
// number its parameters 1 to n, each once (parameters@ArgumentOrder).
func validateIndexes(meta *FuncMeta) {
	n := len(meta.Params) + len(meta.PositionalArgs)
	indexes := make([]int, 0, n)
	for _, p := range meta.Params {
		indexes = append(indexes, p.Index)
	}
	for _, a := range meta.PositionalArgs {
		indexes = append(indexes, a.Index)
	}
	zero := 0
	valid := true
	seen := make(map[int]bool, n)
	for _, i := range indexes {
		if i == 0 {
			zero++
		}
		if i < 1 || i > n || seen[i] {
			valid = false
		}
		seen[i] = true
	}
	if zero == n {
		return
	}
	if !valid {
		panic(fmt.Sprintf("venom: %s: parameter Index values must all be zero or number the %d parameters from 1, each once, got %v",
			meta.FullName, n, indexes))
	}
}

// validatePositionalArgs enforces the five positional-argument invariants
// in registry@PositionalValidation. Panics if any invariant is violated.
func validatePositionalArgs(meta *FuncMeta) {
	args := meta.PositionalArgs
	if len(args) == 0 {
		return
	}

	// Sort a copy by position for ordered checks.
	sorted := make([]PositionalArgMeta, len(args))
	copy(sorted, args)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].Position < sorted[j].Position
	})

	// duplicate_position — no two positional args share the same position.
	seen := make(map[int]string, len(sorted))
	for _, a := range sorted {
		if prev, dup := seen[a.Position]; dup {
			panic(fmt.Sprintf("venom: %s: positional args %q and %q share position %d",
				meta.FullName, prev, a.Name, a.Position))
		}
		seen[a.Position] = a.Name
	}

	// multiple_variadic — at most one variadic arg per command.
	var variadics []string
	for _, a := range sorted {
		if a.Cardinality == ArgVariadic {
			variadics = append(variadics, a.Name)
		}
	}
	if len(variadics) > 1 {
		panic(fmt.Sprintf("venom: %s: multiple variadic positional args: %v",
			meta.FullName, variadics))
	}

	// required_after_optional — all required args must precede any optional ones.
	seenOptional := false
	for _, a := range sorted {
		if a.Cardinality == ArgOptional {
			seenOptional = true
		}
		if a.Cardinality == ArgRequired && seenOptional {
			panic(fmt.Sprintf("venom: %s: required positional arg %q (position %d) follows an optional arg",
				meta.FullName, a.Name, a.Position))
		}
	}

	// variadic_not_last — a variadic arg must have the highest position,
	// whatever the positions are (zero and negative included). sorted is in
	// ascending position order with no duplicates, so the variadic must be
	// its final element.
	if len(variadics) == 1 {
		last := sorted[len(sorted)-1]
		if last.Cardinality != ArgVariadic {
			for _, a := range sorted {
				if a.Cardinality == ArgVariadic {
					panic(fmt.Sprintf("venom: %s: variadic arg %q (position %d) must be after all other positional args (e.g. %q at position %d)",
						meta.FullName, a.Name, a.Position, last.Name, last.Position))
				}
			}
		}
	}

	// variadic_not_slice — variadic args must have type "[]string".
	for _, a := range sorted {
		if a.Cardinality == ArgVariadic && a.Type != "[]string" {
			panic(fmt.Sprintf("venom: %s: variadic positional arg %q must have type []string, got %q",
				meta.FullName, a.Name, a.Type))
		}
	}
}

// funcName extracts the runtime-qualified name from a function value using
// reflection. Panics if fn is not a function or the name cannot be resolved.
func funcName(fn interface{}) string {
	v := reflect.ValueOf(fn)
	if v.Kind() != reflect.Func {
		panic(fmt.Sprintf("venom: expected a function, got %T", fn))
	}
	pc := v.Pointer()
	f := runtime.FuncForPC(pc)
	if f == nil {
		panic(fmt.Sprintf("venom: cannot resolve function name for %T", fn))
	}
	return f.Name()
}

// lookupMeta finds registered metadata for a function value. Returns an error
// if the function has not been registered (typically meaning codegen has not
// been run).
func lookupMeta(fn interface{}) (*FuncMeta, error) {
	name := funcName(fn) // panics on non-function
	mu.Lock()
	defer mu.Unlock()
	meta, ok := registry[name]
	if !ok {
		// A main package under go test is named by its import path
		// (registry@MainPackageFallback).
		if alt, isOwn := mainPackageName(name, binaryPackagePath()); isOwn {
			meta, ok = registry[alt]
		}
	}
	if !ok {
		return nil, fmt.Errorf("venom: no metadata registered for %s; did you run go generate?", name)
	}
	meta.Func = sliceCallable(fn)
	return meta, nil
}

// binaryPackagePath returns the path the go command recorded for this binary:
// the import path of a program's main package or, in a test binary, of the
// package under test, with ".test" appended unless that package is itself a
// main package. It is "" when the binary carries no build information.
var binaryPackagePath = sync.OnceValue(func() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	return info.Path
})

// mainPackageName implements registry@MainPackageFallback: when name, a
// runtime function name, belongs to the package at import path binaryPkg, it
// returns the name the generator registered for that function in a main
// package, "main." and the rest. A function of any other package yields
// false, so the fallback never resolves across packages.
func mainPackageName(name, binaryPkg string) (string, bool) {
	for _, pkg := range []string{binaryPkg, strings.TrimSuffix(binaryPkg, ".test")} {
		if pkg == "" {
			continue
		}
		if rest, ok := strings.CutPrefix(name, escapeImportPath(pkg)+"."); ok && rest != "" {
			return "main." + rest, true
		}
	}
	return "", false
}

// escapeImportPath returns the symbol prefix the Go linker gives a package
// with import path path (registry@RuntimeFunctionName): control characters,
// spaces, non-ASCII bytes, '%', '"' and every dot after the last slash become
// %xx. The generator applies the same escaping to FullName.
func escapeImportPath(path string) string {
	const hex = "0123456789abcdef"
	slash := strings.LastIndex(path, "/")
	var b strings.Builder
	for i := 0; i < len(path); i++ {
		c := path[i]
		if c <= ' ' || (c == '.' && i > slash) || c == '%' || c == '"' || c >= 0x7F {
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&0xF])
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

// sliceCallable returns fn in the form dispatch calls it, with one value per
// parameter (registry@MetadataLookup). A variadic function is wrapped so its
// final parameter takes the slice the generator declares for it: a
// "...string" parameter has metadata type "[]string" (parameters@TypeRendering)
// and reflect's Call would otherwise take that slice for a single element.
func sliceCallable(fn interface{}) interface{} {
	v := reflect.ValueOf(fn)
	t := v.Type()
	if !t.IsVariadic() {
		return fn
	}
	in := make([]reflect.Type, t.NumIn())
	for i := range in {
		in[i] = t.In(i)
	}
	out := make([]reflect.Type, t.NumOut())
	for i := range out {
		out[i] = t.Out(i)
	}
	return reflect.MakeFunc(reflect.FuncOf(in, out, false), v.CallSlice).Interface()
}
