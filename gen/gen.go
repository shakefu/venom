// Package gen implements code generation for the venom CLI framework.
//
// It parses Go source files to find venom.Execute() and App.Build() calls,
// extracts function metadata (parameter names, types, and comment
// annotations), and writes a venom_gen.go file containing init() code that
// registers each command.
package gen

import (
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// funcInfo holds extracted metadata for a single command function.
type funcInfo struct {
	FuncName    string      // Original Go function name, e.g. "serve"
	FullName    string      // Runtime-qualified name, e.g. "main.serve"
	CommandPath []string    // Derived command hierarchy
	Description string      // From @cmd annotation on doc comment
	Params      []paramInfo // Extracted parameters (excluding context.Context)
	Args        []argInfo   // Positional arguments (from @arg annotation)
}

// paramInfo holds extracted metadata for a single function parameter.
type paramInfo struct {
	Name     string
	Type     string
	FlagName string
	Short    string
	Default  string
	Desc     string
	Required bool
	Live     bool // type is *venom.Setting[T]; Type is then T
	Secret   bool
	Index    int // parameters@ArgumentOrder; zero unless a positional precedes a flag
}

// argInfo holds extracted metadata for a positional argument.
type argInfo struct {
	Name        string
	Type        string
	Position    int
	Cardinality string // "required", "optional", "variadic"
	Default     string
	Desc        string
	Index       int // parameters@ArgumentOrder; zero unless a positional precedes a flag
}

// Generate is the main entry point. It parses all .go files in dir (excluding
// *_test.go and venom_gen.go), finds venom.Execute() and App.Build() calls,
// extracts function metadata, and writes venom_gen.go.
//
// An Execute or Build call that passes the package's functions but is not
// recognised as a venom app registers nothing; Generate reports each one as a
// warning line on os.Stderr. Use GenerateWithWarnings to send them elsewhere.
func Generate(dir string) error {
	return GenerateWithWarnings(dir, os.Stderr)
}

// GenerateWithWarnings is Generate with the skipped-call warnings written to
// warnings instead of os.Stderr (generation@SkippedCallWarning). A nil writer
// discards them. Warnings never change the result.
func GenerateWithWarnings(dir string, warnings io.Writer) error {
	if warnings == nil {
		warnings = io.Discard
	}
	fset := token.NewFileSet()

	// Parse all Go files in the directory.
	filter := func(fi os.FileInfo) bool {
		name := fi.Name()
		if strings.HasSuffix(name, "_test.go") {
			return false
		}
		if name == "venom_gen.go" {
			return false
		}
		return true
	}

	pkgs, err := parser.ParseDir(fset, dir, filter, parser.ParseComments)
	if err != nil {
		return fmt.Errorf("gen: parsing directory %s: %w", dir, err)
	}

	// Implements generation@SourceDiscovery: packages and files are visited in
	// name order so the output does not depend on map iteration order.
	for _, pkgName := range slices.Sorted(maps.Keys(pkgs)) {
		pkg := pkgs[pkgName]
		files := make([]*ast.File, 0, len(pkg.Files))
		for _, fileName := range slices.Sorted(maps.Keys(pkg.Files)) {
			files = append(files, pkg.Files[fileName])
		}

		disc := newDiscovery(files)
		funcNames, skipped := disc.findExecuteCalls(files)
		for _, call := range skipped {
			// A failed write is ignored: warnings are advisory.
			_, _ = fmt.Fprintf(warnings, "%s:%d: warning: %s was not recognised as a venom app call, so its functions were not registered\n",
				fset.Position(call.Pos()).Filename, fset.Position(call.Pos()).Line, types.ExprString(call))
		}
		if len(funcNames) == 0 {
			continue
		}

		// Determine the package path for FullName.
		pkgPath := pkgName
		if pkgName != "main" {
			// For non-main packages, compute import path from go.mod.
			modPath, modDir := findModulePath(dir)
			if modPath != "" {
				// Implements generation@QualifiedNameDerivation: modDir is
				// absolute, so dir must be too or Rel fails.
				absDir, err := filepath.Abs(dir)
				if err != nil {
					return fmt.Errorf("gen: resolving directory %s: %w", dir, err)
				}
				rel, err := filepath.Rel(modDir, absDir)
				if err == nil && rel != "." {
					pkgPath = modPath + "/" + filepath.ToSlash(rel)
				} else {
					pkgPath = modPath
				}
			}
			pkgPath = escapeImportPath(pkgPath)
		}

		var infos []*funcInfo
		for _, name := range funcNames {
			info, err := disc.extractFuncMeta(fset, files, name, pkgPath)
			if err != nil {
				return err
			}
			infos = append(infos, info)
		}

		if err := writeGenFile(dir, pkgName, infos); err != nil {
			return err
		}
	}

	return nil
}

// parseAnnotations parses a comment string containing @-prefixed annotations.
//
// Supported annotations: @short, @default, @desc, @required, @secret, @cmd,
// @arg. Values can be bare words or quoted strings. @required and @secret
// have no value.
//
// Example: `@short p @default 8080 @desc "port to listen on"`
// Returns: {"short": "p", "default": "8080", "desc": "port to listen on"}
func parseAnnotations(comment string) map[string]string {
	result := make(map[string]string)

	// Strip leading // or /* */ comment markers.
	comment = strings.TrimSpace(comment)
	comment = strings.TrimPrefix(comment, "//")
	comment = strings.TrimPrefix(comment, "/*")
	comment = strings.TrimSuffix(comment, "*/")
	comment = strings.TrimSpace(comment)

	i := 0
	runes := []rune(comment)
	n := len(runes)

	for i < n {
		// Find the next @ tag.
		if runes[i] != '@' {
			i++
			continue
		}

		// Extract tag name.
		i++ // skip @
		tagStart := i
		for i < n && !unicode.IsSpace(runes[i]) && runes[i] != '@' {
			i++
		}
		tag := string(runes[tagStart:i])
		if tag == "" {
			continue
		}

		// Skip whitespace between tag and value.
		for i < n && unicode.IsSpace(runes[i]) {
			i++
		}

		// @required and @secret have no value.
		if tag == "required" || tag == "secret" {
			result[tag] = "true"
			continue
		}

		// If next char is @, the tag has no value.
		if i >= n || runes[i] == '@' {
			result[tag] = ""
			continue
		}

		// Extract value: quoted or bare word(s).
		var value string
		if runes[i] == '"' {
			// Quoted value: read until closing quote.
			i++ // skip opening quote
			valStart := i
			for i < n && runes[i] != '"' {
				i++
			}
			value = string(runes[valStart:i])
			if i < n {
				i++ // skip closing quote
			}
		} else {
			// Bare value: read until next @ or end.
			valStart := i
			for i < n && runes[i] != '@' {
				i++
			}
			value = strings.TrimSpace(string(runes[valStart:i]))
		}

		result[tag] = value
	}

	return result
}

// venomImportPath is the import path whose Execute and Build calls are
// discovered.
const venomImportPath = "github.com/shakefu/venom"

// pkgDecl is a package-level declaration together with the file declaring it,
// whose imports decide what its type expressions mean.
type pkgDecl[T ast.Node] struct {
	file *ast.File
	node T
}

// discovery implements generation@SourceDiscovery. It recognizes venom calls
// syntactically, using the parser's file-local identifier resolution plus a
// package-level index for declarations made in other files; no type checker
// is involved.
type discovery struct {
	// venomName is the identifier each file binds to the venom package.
	venomName map[*ast.File]string
	// importsVenom holds the files that import venom in any form, including
	// the dot and blank imports that bind no package identifier.
	importsVenom map[*ast.File]bool
	// vars and funcs index package-level variable and function declarations.
	vars  map[string]pkgDecl[*ast.ValueSpec]
	funcs map[string]pkgDecl[*ast.FuncDecl]
}

// newDiscovery indexes the package's files.
func newDiscovery(files []*ast.File) *discovery {
	d := &discovery{
		venomName:    make(map[*ast.File]string),
		importsVenom: make(map[*ast.File]bool),
		vars:         make(map[string]pkgDecl[*ast.ValueSpec]),
		funcs:        make(map[string]pkgDecl[*ast.FuncDecl]),
	}

	for _, file := range files {
		for _, imp := range file.Imports {
			path, err := strconv.Unquote(imp.Path.Value)
			if err != nil || path != venomImportPath {
				continue
			}
			d.importsVenom[file] = true
			name := "venom"
			if imp.Name != nil {
				name = imp.Name.Name
			}
			// Blank and dot imports bind no package identifier.
			if name != "_" && name != "." {
				d.venomName[file] = name
			}
		}

		for _, decl := range file.Decls {
			switch decl := decl.(type) {
			case *ast.FuncDecl:
				if decl.Recv == nil {
					if _, dup := d.funcs[decl.Name.Name]; !dup {
						d.funcs[decl.Name.Name] = pkgDecl[*ast.FuncDecl]{file, decl}
					}
				}
			case *ast.GenDecl:
				if decl.Tok != token.VAR {
					continue
				}
				for _, spec := range decl.Specs {
					vs, ok := spec.(*ast.ValueSpec)
					if !ok {
						continue
					}
					for _, name := range vs.Names {
						if _, dup := d.vars[name.Name]; !dup {
							d.vars[name.Name] = pkgDecl[*ast.ValueSpec]{file, vs}
						}
					}
				}
			}
		}
	}

	return d
}

// findExecuteCalls walks the files in order and returns the identifier
// arguments of every venom Execute or Build call. Both register the same set
// of command functions; the gen tool treats them identically. It also returns
// the skipped calls generation@SkippedCallWarning defines, in the same order.
func (d *discovery) findExecuteCalls(files []*ast.File) (funcNames []string, skipped []*ast.CallExpr) {
	for _, file := range files {
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}

			if !d.isExecuteCall(file, call) {
				if d.isSkippedCall(file, call) {
					skipped = append(skipped, call)
				}
				return true
			}

			// Extract function name identifiers from arguments.
			for _, arg := range call.Args {
				if ident, ok := arg.(*ast.Ident); ok {
					funcNames = append(funcNames, ident.Name)
				}
			}

			return true
		})
	}

	return funcNames, skipped
}

// isSkippedCall reports whether call, which appears in file and is not an
// accepted venom call, looks like one that was meant to register functions:
// an Execute or Build selector call, in a file that imports venom, passing a
// package-level function by name (generation@SkippedCallWarning).
func (d *discovery) isSkippedCall(file *ast.File, call *ast.CallExpr) bool {
	fn, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok || (fn.Sel.Name != "Execute" && fn.Sel.Name != "Build") || !d.importsVenom[file] {
		return false
	}
	for _, arg := range call.Args {
		ident, ok := arg.(*ast.Ident)
		if !ok {
			continue
		}
		if ident.Obj == nil {
			// Not declared in this file: a function of another file.
			if _, ok := d.funcs[ident.Name]; ok {
				return true
			}
		} else if decl, ok := ident.Obj.Decl.(*ast.FuncDecl); ok && decl.Recv == nil {
			return true
		}
	}
	return false
}

// isExecuteCall reports whether call, which appears in file, is an Execute or
// Build call on the venom package or on a venom App expression.
func (d *discovery) isExecuteCall(file *ast.File, call *ast.CallExpr) bool {
	fn, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok || (fn.Sel.Name != "Execute" && fn.Sel.Name != "Build") {
		return false
	}
	return d.isVenomPkg(file, fn.X) || d.isAppExpr(file, fn.X, nil)
}

// isVenomPkg reports whether expr, which appears in file, is the identifier
// that file's import declaration binds to the venom package. An identifier the
// parser resolved to a declaration in the file is something else that shadows
// or merely shares the name.
func (d *discovery) isVenomPkg(file *ast.File, expr ast.Expr) bool {
	ident, ok := expr.(*ast.Ident)
	if !ok || ident.Obj != nil {
		return false
	}
	name, ok := d.venomName[file]
	return ok && ident.Name == name
}

// isAppType reports whether expr, a type expression in file, is venom's App
// or a pointer to it.
func (d *discovery) isAppType(file *ast.File, expr ast.Expr) bool {
	expr = ast.Unparen(expr)
	if star, ok := expr.(*ast.StarExpr); ok {
		expr = ast.Unparen(star.X)
	}
	sel, ok := expr.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == "App" && d.isVenomPkg(file, sel.X)
}

// isAppExpr reports whether expr, which appears in file, is a venom App
// expression as generation@SourceDiscovery defines it. seen guards against
// revisiting an identifier while following initializers.
func (d *discovery) isAppExpr(file *ast.File, expr ast.Expr, seen map[*ast.ValueSpec]bool) bool {
	expr = ast.Unparen(expr)
	if call, ok := expr.(*ast.CallExpr); ok {
		return d.isAppCall(file, call)
	}
	ident, ok := expr.(*ast.Ident)
	if !ok {
		return false
	}

	if ident.Obj == nil {
		// Not declared in this file: a package-level variable of another file.
		decl, ok := d.vars[ident.Name]
		return ok && d.isAppValueSpec(decl.file, decl.node, ident.Name, seen)
	}

	switch decl := ident.Obj.Decl.(type) {
	case *ast.Field:
		// Parameter, receiver, or named result.
		return d.isAppType(file, decl.Type)
	case *ast.ValueSpec:
		return d.isAppValueSpec(file, decl, ident.Name, seen)
	case *ast.AssignStmt:
		// Short variable declaration.
		if len(decl.Lhs) != len(decl.Rhs) {
			return false
		}
		for i, lhs := range decl.Lhs {
			if l, ok := lhs.(*ast.Ident); ok && l.Obj == ident.Obj {
				return d.isAppExpr(file, decl.Rhs[i], seen)
			}
		}
	}
	return false
}

// isAppValueSpec reports whether the variable name declared by spec, a var
// declaration in file, is an App: by its declared type when it has one,
// otherwise by its initializer.
func (d *discovery) isAppValueSpec(file *ast.File, spec *ast.ValueSpec, name string, seen map[*ast.ValueSpec]bool) bool {
	if spec.Type != nil {
		return d.isAppType(file, spec.Type)
	}
	if len(spec.Names) != len(spec.Values) || seen[spec] {
		return false
	}
	if seen == nil {
		seen = make(map[*ast.ValueSpec]bool)
	}
	seen[spec] = true
	for i, n := range spec.Names {
		if n.Name == name {
			return d.isAppExpr(file, spec.Values[i], seen)
		}
	}
	return false
}

// isAppCall reports whether call, which appears in file, yields an App: a
// venom New call, or a call of a package-level function declared to return
// exactly one App.
func (d *discovery) isAppCall(file *ast.File, call *ast.CallExpr) bool {
	switch fn := ast.Unparen(call.Fun).(type) {
	case *ast.SelectorExpr:
		return fn.Sel.Name == "New" && d.isVenomPkg(file, fn.X)
	case *ast.Ident:
		declFile, decl := file, (*ast.FuncDecl)(nil)
		if fn.Obj == nil {
			if p, ok := d.funcs[fn.Name]; ok {
				declFile, decl = p.file, p.node
			}
		} else if fd, ok := fn.Obj.Decl.(*ast.FuncDecl); ok {
			decl = fd
		}
		if decl == nil || decl.Recv != nil || decl.Type.Results == nil {
			return false
		}
		results := decl.Type.Results.List
		return len(results) == 1 && len(results[0].Names) <= 1 && d.isAppType(declFile, results[0].Type)
	}
	return false
}

// extractFuncMeta finds a function declaration by name and extracts its
// metadata. Implements generation@FunctionRegistration: files are searched in
// the given (filename) order and methods never match, since a method cannot be
// the function a bare identifier argument names.
func (d *discovery) extractFuncMeta(fset *token.FileSet, files []*ast.File, funcName string, pkgPath string) (*funcInfo, error) {
	for _, file := range files {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || fn.Name.Name != funcName {
				continue
			}

			info := &funcInfo{
				FuncName:    funcName,
				FullName:    pkgPath + "." + funcName,
				CommandPath: funcNameToCommandPath(funcName),
			}

			// Extract @cmd description from doc comment.
			if fn.Doc != nil {
				for _, c := range fn.Doc.List {
					annotations := parseAnnotations(c.Text)
					if desc, ok := annotations["cmd"]; ok {
						info.Description = desc
					}
				}
			}

			// Extract parameters and positional args, skipping context.Context.
			if fn.Type.Params != nil {
				if err := d.extractFuncParams(fset, file, fn, info); err != nil {
					return nil, err
				}
			}

			return info, nil
		}
	}

	return nil, fmt.Errorf("gen: function %q not found in source files", funcName)
}

// supportedTypes holds the type names of the parameters@ParameterTypes
// catalogue, which settings@BuiltinConversions lists too. They are the types
// parameters@SupportedParameterTypes allows: any of them for a flag, a live
// type argument or a positional argument, "[]string" making a positional
// argument the variadic one.
var supportedTypes = map[string]bool{
	"string":        true,
	"int":           true,
	"int64":         true,
	"float64":       true,
	"bool":          true,
	"[]string":      true,
	"time.Duration": true,
}

// Hints closing the unsupported-type errors of parameters@ExtractionErrors.
const (
	flagTypesHint       = "use string, int, int64, float64, bool, []string or time.Duration"
	liveTypesHint       = "use *venom.Setting[T] with T one of string, int, int64, float64, bool, []string or time.Duration"
	positionalTypesHint = "use string, int, int64, float64, bool or time.Duration, or []string for the variadic argument"
)

// extractFuncParams extracts parameter and positional arg info from a function
// declaration, populating info.Params and info.Args. context.Context parameters
// are skipped. A *venom.Setting[T] parameter is a live flag parameter of
// type T (parameters@LiveParameterType) and cannot carry @arg. The checks run
// in parameters@ExtractionChecks order and the first failure is returned.
func (d *discovery) extractFuncParams(fset *token.FileSet, file *ast.File, fn *ast.FuncDecl, info *funcInfo) error {
	argPos := 0
	// index counts the non-context parameters in declaration order;
	// argBeforeFlag records that the legacy order, flags then positionals,
	// is not the signature's (parameters@ArgumentOrder).
	index := 0
	argBeforeFlag := false

	// Fields that take annotations, grouped by the source line they begin on
	// (parameters@SharedCommentLine).
	sameLine := make(map[int][]*ast.Field)
	for _, field := range fn.Type.Params.List {
		if len(field.Names) > 0 && renderType(field.Type) != "context.Context" {
			line := fset.Position(field.Pos()).Line
			sameLine[line] = append(sameLine[line], field)
		}
	}

	for _, field := range fn.Type.Params.List {
		typeName := renderType(field.Type)
		liveType, live := d.liveParamType(file, field.Type)

		// Skip context.Context.
		if typeName == "context.Context" {
			continue
		}

		// Look for inline comment on the same line as this parameter.
		comment := findParamComment(fset, file, field)
		annotations := make(map[string]string)
		if comment != "" {
			annotations = parseAnnotations(comment)
		}

		line := fset.Position(field.Pos()).Line
		if shared := sameLine[line]; len(shared) > 1 && hasParamAnnotation(annotations) {
			return fmt.Errorf("gen: %s: parameters %q and %q both begin on line %d and would share the annotations of one comment; declare each annotated parameter on its own line",
				info.FullName, shared[0].Names[0].Name, shared[1].Names[0].Name, line)
		}

		for _, name := range field.Names {
			_, isArg := annotations["arg"]
			if live && isArg {
				return fmt.Errorf("gen: %s: parameter %q: a live parameter cannot be a positional argument", info.FullName, name.Name)
			}
			switch {
			case live:
				if !supportedTypes[liveType] {
					return fmt.Errorf("gen: %s: parameter %q: unsupported type %q for a live parameter; %s", info.FullName, name.Name, typeName, liveTypesHint)
				}
			case !supportedTypes[typeName] && isArg:
				return fmt.Errorf("gen: %s: parameter %q: unsupported type %q for a positional argument; %s", info.FullName, name.Name, typeName, positionalTypesHint)
			case !supportedTypes[typeName]:
				return fmt.Errorf("gen: %s: parameter %q: unsupported type %q for a flag; %s", info.FullName, name.Name, typeName, flagTypesHint)
			}
			index++
			if isArg {
				// Route to positional arg.
				a := argInfo{
					Name:     name.Name,
					Type:     typeName,
					Position: argPos,
					Index:    index,
				}
				argPos++

				// Determine cardinality (parameters@PositionalCardinality).
				if typeName == "[]string" {
					a.Cardinality = "variadic"
				} else if _, req := annotations["required"]; req {
					a.Cardinality = "required"
				} else {
					a.Cardinality = "optional"
				}

				if v, ok := annotations["default"]; ok {
					a.Default = v
				}
				if v, ok := annotations["desc"]; ok {
					a.Desc = v
				}

				info.Args = append(info.Args, a)
			} else {
				// Route to flag param (existing logic).
				p := paramInfo{
					Name:     name.Name,
					Type:     typeName,
					FlagName: paramToFlagName(name.Name),
					Index:    index,
				}
				if len(info.Args) > 0 {
					argBeforeFlag = true
				}

				if v, ok := annotations["short"]; ok {
					p.Short = v
				}
				if v, ok := annotations["default"]; ok {
					p.Default = v
				}
				if v, ok := annotations["desc"]; ok {
					p.Desc = v
				}
				if _, ok := annotations["required"]; ok {
					p.Required = true
				}
				if _, ok := annotations["secret"]; ok {
					p.Secret = true
				}
				if live {
					p.Type, p.Live = liveType, true
				}

				if err := checkFlagParam(info, p); err != nil {
					return err
				}
				info.Params = append(info.Params, p)
			}
		}
	}
	if !argBeforeFlag {
		// Flags then positionals is already the signature order: leave Index
		// unrecorded so the generated source does not change.
		for i := range info.Params {
			info.Params[i].Index = 0
		}
		for i := range info.Args {
			info.Args[i].Index = 0
		}
	}
	return nil
}

// checkFlagParam applies the flag checks of parameters@ExtractionChecks to p
// against the flag parameters info already holds: metadata pflag or cobra
// would only reject once the program runs is a generator error instead.
func checkFlagParam(info *funcInfo, p paramInfo) error {
	if len(p.Short) > 1 || (len(p.Short) == 1 && p.Short[0] >= 0x80) {
		return fmt.Errorf("gen: %s: parameter %q: @short %q must be exactly one ASCII character", info.FullName, p.Name, p.Short)
	}
	if p.FlagName == "help" && p.Type != "bool" {
		return fmt.Errorf("gen: %s: parameter %q: flag name \"help\" needs type bool, got %q; rename the parameter", info.FullName, p.Name, p.Type)
	}
	for _, earlier := range info.Params {
		if earlier.FlagName == p.FlagName {
			return fmt.Errorf("gen: %s: parameters %q and %q both derive the flag name %q; rename one", info.FullName, earlier.Name, p.Name, p.FlagName)
		}
	}
	for _, earlier := range info.Params {
		if p.Short != "" && earlier.Short == p.Short {
			return fmt.Errorf("gen: %s: parameters %q and %q both use @short %q", info.FullName, earlier.Name, p.Name, p.Short)
		}
	}
	return nil
}

// hasParamAnnotation reports whether annotations holds one of the parameter
// annotations parameters@AnnotationCatalog lists.
func hasParamAnnotation(annotations map[string]string) bool {
	for _, tag := range []string{"short", "default", "desc", "required", "secret", "arg"} {
		if _, ok := annotations[tag]; ok {
			return true
		}
	}
	return false
}

// liveParamType implements parameters@LiveParameterType: it reports whether
// expr, a parameter type in file, is a pointer to Setting[T] selected from
// the file's venom package identifier, and returns T rendered.
func (d *discovery) liveParamType(file *ast.File, expr ast.Expr) (string, bool) {
	star, ok := ast.Unparen(expr).(*ast.StarExpr)
	if !ok {
		return "", false
	}
	idx, ok := ast.Unparen(star.X).(*ast.IndexExpr)
	if !ok {
		return "", false
	}
	sel, ok := ast.Unparen(idx.X).(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Setting" || !d.isVenomPkg(file, sel.X) {
		return "", false
	}
	return renderType(idx.Index), true
}

// findParamComment returns the inline comment text for a field, if any.
func findParamComment(fset *token.FileSet, file *ast.File, field *ast.Field) string {
	// ast.Field.Comment holds the line comment (trailing comment on same line).
	if field.Comment != nil && len(field.Comment.List) > 0 {
		return field.Comment.List[0].Text
	}

	// Fallback: search file comment groups for one on the same line.
	if len(field.Names) == 0 {
		return ""
	}
	fieldLine := fset.Position(field.Pos()).Line
	for _, cg := range file.Comments {
		for _, c := range cg.List {
			if fset.Position(c.Pos()).Line == fieldLine {
				return c.Text
			}
		}
	}

	return ""
}

// renderType renders a parameter's type expression as Go source text,
// implementing parameters@TypeRendering: enclosing parentheses are dropped and
// a variadic "...T" renders as the slice "[]T" the function body sees.
func renderType(expr ast.Expr) string {
	expr = ast.Unparen(expr)
	if variadic, ok := expr.(*ast.Ellipsis); ok {
		return "[]" + renderType(variadic.Elt)
	}
	return types.ExprString(expr)
}

// funcNameToCommandPath derives a command path from a Go function name.
// It splits on underscores into segments, then converts each segment
// from camelCase to kebab-case. A package prefix (e.g. "main.") is
// stripped first.
//
//	"serve_tls"        → ["serve", "tls"]
//	"main.serve"       → ["serve"]
//	"initProject"      → ["init-project"]
//	"init_fastProject" → ["init", "fast-project"]
func funcNameToCommandPath(name string) []string {
	// Strip package prefix if present.
	if idx := strings.LastIndex(name, "."); idx >= 0 {
		name = name[idx+1:]
	}

	if name == "" {
		return nil
	}

	parts := strings.Split(name, "_")
	// Filter out empty segments from leading/trailing/consecutive underscores,
	// and convert each segment from camelCase to kebab-case.
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != "" {
			out = append(out, paramToFlagName(p))
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// paramToFlagName converts a camelCase parameter name to kebab-case.
// This replicates the logic from the venom package.
func paramToFlagName(param string) string {
	if param == "" {
		return ""
	}

	var b strings.Builder
	runes := []rune(param)
	for i, r := range runes {
		if unicode.IsUpper(r) {
			if i > 0 {
				prevLower := unicode.IsLower(runes[i-1])
				nextLower := i+1 < len(runes) && unicode.IsLower(runes[i+1])
				if prevLower || nextLower {
					b.WriteByte('-')
				}
			}
			b.WriteRune(unicode.ToLower(r))
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// escapeImportPath returns the symbol prefix the Go linker gives a package
// with import path path, as registry@RuntimeFunctionName states it: control
// characters, spaces, non-ASCII bytes, '%', '"' and every dot after the last
// slash become %xx. runtime.FuncForPC reports names with this prefix, so a
// FullName written without it never matches (pk.g is pk%2eg at run time).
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

// findModulePath reads go.mod in the directory (or ancestors) and returns
// the module path and the directory containing go.mod.
func findModulePath(dir string) (string, string) {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return "", ""
	}

	d := absDir
	for {
		modFile := filepath.Join(d, "go.mod")
		data, err := os.ReadFile(modFile)
		if err == nil {
			if modPath := parseModulePath(data); modPath != "" {
				return modPath, d
			}
		}
		parent := filepath.Dir(d)
		if parent == d {
			return "", ""
		}
		d = parent
	}
}

// parseModulePath returns the module path declared by go.mod content, or ""
// when it declares none. Implements generation@QualifiedNameDerivation: the
// directive is read as go.mod syntax (single-line or block form, bare or
// quoted path, trailing // comment) rather than as raw line text.
func parseModulePath(data []byte) string {
	inBlock := false
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)

		if !inBlock {
			rest, ok := strings.CutPrefix(line, "module")
			if !ok || (rest != "" && !strings.ContainsRune(" \t(\"`", rune(rest[0]))) {
				continue
			}
			rest = strings.TrimSpace(rest)
			if after, ok := strings.CutPrefix(rest, "("); ok {
				// Block form: the path is on a following line.
				if after = strings.TrimSpace(after); after != "" && !strings.HasPrefix(after, "//") {
					return ""
				}
				inBlock = true
				continue
			}
			line = rest
		}

		switch {
		case line == "" || strings.HasPrefix(line, "//"):
			if inBlock {
				continue
			}
			return ""
		case line[0] == ')':
			return ""
		case line[0] == '"' || line[0] == '`':
			quoted, err := strconv.QuotedPrefix(line)
			if err != nil {
				return ""
			}
			path, err := strconv.Unquote(quoted)
			if err != nil {
				return ""
			}
			return path
		default:
			if i := strings.Index(line, "//"); i >= 0 {
				line = line[:i]
			}
			if i := strings.IndexAny(line, " \t"); i >= 0 {
				line = line[:i]
			}
			return line
		}
	}
	return ""
}

// writeGenFile writes venom_gen.go to the given directory.
func writeGenFile(dir string, pkgName string, infos []*funcInfo) error {
	var b strings.Builder

	b.WriteString("// Code generated by venom; DO NOT EDIT.\n")
	fmt.Fprintf(&b, "package %s\n\n", pkgName)
	b.WriteString("import \"github.com/shakefu/venom\"\n\n")
	b.WriteString("func init() {\n")

	for _, info := range infos {
		b.WriteString("\tvenom.Register(&venom.FuncMeta{\n")
		fmt.Fprintf(&b, "\t\tFullName:    %q,\n", info.FullName)
		fmt.Fprintf(&b, "\t\tCommandPath: []string{%s},\n", formatStringSlice(info.CommandPath))
		fmt.Fprintf(&b, "\t\tDescription: %q,\n", info.Description)

		if len(info.Params) > 0 {
			b.WriteString("\t\tParams: []venom.ParamMeta{\n")
			for _, p := range info.Params {
				b.WriteString("\t\t\t{")
				fmt.Fprintf(&b, "Name: %q, Type: %q, FlagName: %q", p.Name, p.Type, p.FlagName)
				if p.Short != "" {
					fmt.Fprintf(&b, ", Short: %q", p.Short)
				}
				if p.Default != "" {
					fmt.Fprintf(&b, ", Default: %q", p.Default)
				}
				if p.Desc != "" {
					fmt.Fprintf(&b, ", Desc: %q", p.Desc)
				}
				if p.Required {
					b.WriteString(", Required: true")
				}
				if p.Live {
					b.WriteString(", Live: true")
				}
				if p.Secret {
					b.WriteString(", Secret: true")
				}
				if p.Index != 0 {
					fmt.Fprintf(&b, ", Index: %d", p.Index)
				}
				b.WriteString("},\n")
			}
			b.WriteString("\t\t},\n")
		}

		if len(info.Args) > 0 {
			b.WriteString("\t\tPositionalArgs: []venom.PositionalArgMeta{\n")
			for _, a := range info.Args {
				cardConst := "venom.ArgOptional"
				switch a.Cardinality {
				case "required":
					cardConst = "venom.ArgRequired"
				case "variadic":
					cardConst = "venom.ArgVariadic"
				}
				b.WriteString("\t\t\t{")
				fmt.Fprintf(&b, "Name: %q, Type: %q, Position: %d, Cardinality: %s", a.Name, a.Type, a.Position, cardConst)
				if a.Default != "" {
					fmt.Fprintf(&b, ", Default: %q", a.Default)
				}
				if a.Desc != "" {
					fmt.Fprintf(&b, ", Desc: %q", a.Desc)
				}
				if a.Index != 0 {
					fmt.Fprintf(&b, ", Index: %d", a.Index)
				}
				b.WriteString("},\n")
			}
			b.WriteString("\t\t},\n")
		}

		b.WriteString("\t})\n")
	}

	b.WriteString("}\n")

	// Format the generated code.
	src, err := format.Source([]byte(b.String()))
	if err != nil {
		// If formatting fails, write the unformatted version for debugging.
		return os.WriteFile(filepath.Join(dir, "venom_gen.go"), []byte(b.String()), 0644)
	}

	return os.WriteFile(filepath.Join(dir, "venom_gen.go"), src, 0644)
}

// formatStringSlice formats a slice of strings as Go literal elements.
func formatStringSlice(ss []string) string {
	parts := make([]string, len(ss))
	for i, s := range ss {
		parts[i] = fmt.Sprintf("%q", s)
	}
	return strings.Join(parts, ", ")
}
