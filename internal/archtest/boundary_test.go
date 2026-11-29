package archtest_test

import (
	"flag"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite the binding surface golden files")

const module = "github.com/brian-nunez/earshot"

// layer describes what one group of packages may import.
type layer struct {
	name string
	// internal lists module-relative package prefixes production files may
	// import. A prefix ending in "/" matches a subtree; otherwise it
	// matches one package exactly.
	internal []string
	// external lists third-party module prefixes production files may
	// import. The standard library is always allowed.
	external []string
	// ownSubtree lets a package import packages under its own top two path
	// elements (driver/<name>/..., native/<name>/...), but not siblings.
	ownSubtree bool
	// cgo allows import "C".
	cgo bool
}

// layers maps module-relative package path prefixes to their layer. The
// longest matching prefix wins. Every package in the module must match one;
// a new top-level directory needs an entry here first.
var layers = map[string]layer{
	"api/":        {name: "api", internal: []string{"api/"}},
	"core/domain": {name: "core leaf", internal: []string{"api/"}},
	"core/port":   {name: "core leaf", internal: []string{"api/", "core/domain"}},
	"core/":       {name: "core", internal: []string{"api/", "core/"}},
	"driver/": {
		name:       "driver",
		internal:   []string{"api/", "core/domain", "core/port", "core/audio"},
		external:   []string{"github.com/brian-nunez/bkit/rdb"},
		ownSubtree: true,
	},
	"driver/transcribe/transcribetest": {name: "conformance suite", internal: []string{"api/", "core/domain", "core/port", "core/audio"}},
	"native/": {
		name:       "native",
		internal:   []string{"api/", "core/domain", "core/port"},
		ownSubtree: true,
		cgo:        true,
	},
	"adapter/":  {name: "adapter", internal: []string{"api/", "core/", "driver/", "native/", "adapter/"}},
	"bind/":     {name: "binding", internal: []string{"adapter/host"}},
	"platform/": {name: "platform", internal: []string{"adapter/host"}},
	"server/": {
		name:     "server",
		internal: []string{"api/", "server/"},
		external: []string{"github.com/brian-nunez/bkit/"},
	},
	"internal/archtest": {name: "architecture tests"},
}

// testOnlyImports are module packages test files may import on top of
// their layer's rules.
var testOnlyImports = []string{"driver/transcribe/transcribetest"}

// file is one parsed Go file.
type file struct {
	path string // module-relative file path
	pkg  string // module-relative package path
	test bool
	ast  *ast.File
}

// parseModule parses every Go file in the module, skipping build output,
// testdata, hidden directories, and the native platform projects.
func parseModule(t *testing.T) []file {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	var files []file
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			name := d.Name()
			if rel != "." && (strings.HasPrefix(name, ".") || name == "testdata" || name == "vendor" ||
				rel == "platform/apple" || rel == "platform/android") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(rel, ".go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		files = append(files, file{path: rel, pkg: filepath.ToSlash(filepath.Dir(rel)), test: strings.HasSuffix(rel, "_test.go"), ast: f})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("found no Go files")
	}
	return files
}

// layerOf returns the layer for a module-relative package path.
func layerOf(pkg string) (layer, bool) {
	best := ""
	for prefix := range layers {
		if matches(pkg, prefix) && len(prefix) > len(best) {
			best = prefix
		}
	}
	if best == "" {
		return layer{}, false
	}
	return layers[best], true
}

// matches reports whether pkg is the package prefix, or inside it when
// prefix ends with "/".
func matches(pkg, prefix string) bool {
	if strings.HasSuffix(prefix, "/") {
		return strings.HasPrefix(pkg+"/", prefix)
	}
	return pkg == prefix
}

// isStd reports whether an import path is in the standard library.
func isStd(path string) bool {
	first, _, _ := strings.Cut(path, "/")
	return !strings.Contains(first, ".")
}

func imports(f file) []string {
	out := make([]string, 0, len(f.ast.Imports))
	for _, spec := range f.ast.Imports {
		p, _ := strconv.Unquote(spec.Path.Value)
		out = append(out, p)
	}
	return out
}

func TestEveryPackageBelongsToALayer(t *testing.T) {
	for _, f := range parseModule(t) {
		if _, ok := layerOf(f.pkg); !ok {
			t.Errorf("%s: package %s is in no layer; register it in internal/archtest/boundary_test.go", f.path, f.pkg)
		}
	}
}

func TestPackageArchitectureBoundaries(t *testing.T) {
	for _, f := range parseModule(t) {
		l, ok := layerOf(f.pkg)
		if !ok {
			continue
		}
		for _, imp := range imports(f) {
			if msg := checkImport(f, l, imp); msg != "" {
				t.Errorf("%s (%s layer) imports %q: %s", f.path, l.name, imp, msg)
			}
		}
	}
}

// checkImport returns why f may not import imp, or "" when it may.
func checkImport(f file, l layer, imp string) string {
	switch {
	case imp == "C":
		if !l.cgo {
			return "cgo is allowed only in native/ packages"
		}
		return ""
	case isStd(imp):
		return ""
	case imp == module || strings.HasPrefix(imp, module+"/"):
		rel := strings.TrimPrefix(strings.TrimPrefix(imp, module), "/")
		if f.test && rel == f.pkg {
			return ""
		}
		if slices.Contains(testOnlyImports, rel) {
			// Engines and the adapter run the conformance suite from tests.
			if f.test && (strings.HasPrefix(f.pkg, "driver/") || strings.HasPrefix(f.pkg, "adapter/")) {
				return ""
			}
			return "the conformance suite is for driver and adapter tests only"
		}
		// A package may import its own children, such as an internal/
		// helper, but never a sibling under the same parent.
		if l.ownSubtree && strings.HasPrefix(rel, f.pkg+"/") {
			return ""
		}
		if strings.HasPrefix(f.pkg, "driver/") && strings.HasPrefix(rel, "driver/") {
			return "drivers may not depend on other drivers"
		}
		if strings.HasPrefix(f.pkg, "native/") && strings.HasPrefix(rel, "native/") {
			return "native packages may not depend on each other"
		}
		for _, prefix := range l.internal {
			if matches(rel, prefix) {
				return ""
			}
		}
		return "not allowed by the layer table"
	default:
		for _, prefix := range l.external {
			if matches(imp, prefix) || strings.HasPrefix(imp, strings.TrimSuffix(prefix, "/")+"/") {
				return ""
			}
		}
		return "third-party imports need an entry in the layer table and Brian's approval"
	}
}

// TestCoreReadsTimeThroughTheClockPort keeps the core deterministic: the
// wall clock comes only from port.Clock.
func TestCoreReadsTimeThroughTheClockPort(t *testing.T) {
	banned := map[string]bool{
		"Now": true, "Since": true, "Until": true, "Sleep": true, "After": true,
		"AfterFunc": true, "NewTimer": true, "NewTicker": true, "Tick": true,
	}
	for _, f := range parseModule(t) {
		if f.test || !strings.HasPrefix(f.pkg, "core/") {
			continue
		}
		// Resolve the local name of the time package, including renames.
		local := ""
		for _, spec := range f.ast.Imports {
			if p, _ := strconv.Unquote(spec.Path.Value); p == "time" {
				local = "time"
				if spec.Name != nil {
					local = spec.Name.Name
				}
			}
		}
		if local == "" {
			continue
		}
		if local == "." || local == "_" {
			t.Errorf("%s: imports time as %q; the clock rule cannot follow it", f.path, local)
			continue
		}
		ast.Inspect(f.ast, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if id, ok := sel.X.(*ast.Ident); ok && id.Name == local && banned[sel.Sel.Name] {
				t.Errorf("%s: time.%s in the core; read time from port.Clock and leave scheduling to the adapter", f.path, sel.Sel.Name)
			}
			return true
		})
	}
}

// closureBanned lists packages that must not appear anywhere in the
// dependency closure of the core and api packages: no network, database,
// process, cgo, file path, or randomness. os, io/fs, and syscall do appear,
// through fmt and time, and are banned only as direct imports.
var closureBanned = []string{
	"net", "net/http", "crypto/tls", "database/sql", "os/exec", "path/filepath", "runtime/cgo", "crypto/rand",
}

// TestCoreDependencyClosure checks the transitive imports of core and api
// production code, so an api type cannot drag I/O into the core.
func TestCoreDependencyClosure(t *testing.T) {
	cmd := exec.CommandContext(t.Context(), "go", "list", "-deps", module+"/core/...", module+"/api/...")
	cmd.Dir = filepath.Join("..", "..")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	for dep := range strings.FieldsSeq(string(out)) {
		if slices.Contains(closureBanned, dep) {
			t.Errorf("core or api depends on %s, directly or through an import", dep)
		}
	}
}

// TestNoBypassDirectives fails on lint suppressions and test skips, so a
// check is fixed in code instead of silenced.
func TestNoBypassDirectives(t *testing.T) {
	for _, f := range parseModule(t) {
		for _, group := range f.ast.Comments {
			for _, c := range group.List {
				text := strings.TrimSpace(strings.TrimPrefix(c.Text, "//"))
				switch {
				case strings.HasPrefix(text, "nolint"), strings.HasPrefix(text, "lint:"), strings.Contains(c.Text, "#"+"nosec"):
					t.Errorf("%s: suppression directive %q", f.path, c.Text)
				case generatedHeader.MatchString(c.Text):
					t.Errorf("%s: generated-file header %q; no generated Go is tracked, and the header silences linters", f.path, c.Text)
				case strings.HasPrefix(text, "+build"):
					t.Errorf("%s: legacy build constraint %q", f.path, c.Text)
				case strings.HasPrefix(text, "go:build") && text != "go:build integration":
					t.Errorf("%s: build constraint %q can exclude the file from checks; only \"integration\" is allowed", f.path, c.Text)
				}
			}
		}
		if suffix := osArchSuffix(f.path); suffix != "" {
			t.Errorf("%s: the _%s filename suffix builds the file only on that platform, hiding it from checks", f.path, suffix)
		}
		if !f.test {
			continue
		}
		ast.Inspect(f.ast, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok && slices.Contains([]string{"Skip", "Skipf", "SkipNow", "Short"}, sel.Sel.Name) {
				t.Errorf("%s: test skip %s; fix or delete the test", f.path, sel.Sel.Name)
			}
			return true
		})
	}
}

// generatedHeader matches the comment that makes linters skip a file.
var generatedHeader = regexp.MustCompile(`^// Code generated .* DO NOT EDIT\.$`)

// knownOS and knownArch are the GOOS and GOARCH values a filename suffix
// can restrict a file to.
var (
	knownOS = []string{
		"aix", "android", "darwin", "dragonfly", "freebsd", "hurd", "illumos", "ios", "js",
		"linux", "nacl", "netbsd", "openbsd", "plan9", "solaris", "wasip1", "windows", "zos",
	}
	knownArch = []string{
		"386", "amd64", "arm", "arm64", "loong64", "mips", "mips64", "mips64le", "mipsle",
		"ppc64", "ppc64le", "riscv64", "s390x", "wasm",
	}
)

// osArchSuffix returns the GOOS or GOARCH suffix that restricts a file
// name, such as "plan9" in x_plan9_test.go, or "".
func osArchSuffix(path string) string {
	name := strings.TrimSuffix(strings.TrimSuffix(filepath.Base(path), ".go"), "_test")
	parts := strings.Split(name, "_")
	if len(parts) < 2 {
		return ""
	}
	last := parts[len(parts)-1]
	if slices.Contains(knownOS, last) || slices.Contains(knownArch, last) {
		return last
	}
	return ""
}

// bannedStd lists standard library packages each layer's production files
// may not import. depguard enforces the same lists; this test keeps them
// enforced if a linter exclusion ever drifts.
var bannedStd = map[string][]string{
	"*":         {"unsafe", "os/exec", "math/rand", "math/rand/v2", "reflect", "log", "log/slog", "flag", "testing"},
	"api":       {"os", "database/sql", "syscall"},
	"core":      {"os", "io/fs", "path/filepath", "net", "net/http", "database/sql", "syscall", "runtime/cgo", "crypto/rand"},
	"core leaf": {"os", "io/fs", "path/filepath", "net", "net/http", "database/sql", "syscall", "runtime/cgo"},
}

// TestStandardLibraryBans keeps footgun and I/O packages out of the layers
// that must not use them. Entry points under cmd/ may use flag and log, and
// the conformance suite may use testing.
func TestStandardLibraryBans(t *testing.T) {
	for _, f := range parseModule(t) {
		if f.test || isEntryPoint(f.pkg) {
			continue
		}
		l, ok := layerOf(f.pkg)
		if !ok {
			continue
		}
		banned := slices.Concat(bannedStd["*"], bannedStd[l.name])
		if l.name == "conformance suite" {
			banned = slices.DeleteFunc(slices.Clone(banned), func(p string) bool { return p == "testing" })
		}
		for _, imp := range imports(f) {
			if slices.Contains(banned, imp) {
				t.Errorf("%s (%s layer) imports %q, which this layer may not use", f.path, l.name, imp)
			}
		}
	}
}

// TestNoUserIO keeps libraries from writing to the terminal or ending the
// process: they return errors and emit events. Only cmd/ entry points may.
func TestNoUserIO(t *testing.T) {
	banned := map[string][]string{
		"fmt": {"Print", "Printf", "Println"},
		"os":  {"Exit", "Stdout", "Stderr", "Stdin"},
		"log": {"Print", "Printf", "Println", "Fatal", "Fatalf", "Fatalln", "Panic", "Panicf", "Panicln"},
	}
	for _, f := range parseModule(t) {
		if f.test || isEntryPoint(f.pkg) {
			continue
		}
		ast.Inspect(f.ast, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if id, ok := sel.X.(*ast.Ident); ok && slices.Contains(banned[id.Name], sel.Sel.Name) {
				t.Errorf("%s: %s.%s in library code; return errors or emit events", f.path, id.Name, sel.Sel.Name)
			}
			return true
		})
	}
}

// bindable lists the parameter and result types gomobile can bind, besides
// types the binding package declares itself.
var bindable = map[string]bool{
	"bool": true, "int": true, "int8": true, "int16": true, "int32": true, "int64": true,
	"float32": true, "float64": true, "string": true, "[]byte": true, "error": true,
}

// exprString renders a type expression.
func exprString(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.StarExpr:
		return "*" + exprString(x.X)
	case *ast.ArrayType:
		if x.Len == nil {
			return "[]" + exprString(x.Elt)
		}
		return "[...]" + exprString(x.Elt)
	case *ast.SelectorExpr:
		return exprString(x.X) + "." + x.Sel.Name
	case *ast.MapType:
		return "map[" + exprString(x.Key) + "]" + exprString(x.Value)
	case *ast.FuncType:
		return "func"
	case *ast.ChanType:
		return "chan"
	case *ast.InterfaceType:
		return "interface{}"
	default:
		return "unsupported"
	}
}

func fields(fl *ast.FieldList) []string {
	if fl == nil {
		return nil
	}
	var out []string
	for _, f := range fl.List {
		typ := exprString(f.Type)
		if len(f.Names) == 0 {
			out = append(out, typ)
		}
		for _, n := range f.Names {
			out = append(out, n.Name+" "+typ)
		}
	}
	return out
}

func signature(name string, ft *ast.FuncType) string {
	sig := name + "(" + strings.Join(fields(ft.Params), ", ") + ")"
	if res := fields(ft.Results); len(res) == 1 {
		sig += " " + res[0]
	} else if len(res) > 1 {
		sig += " (" + strings.Join(res, ", ") + ")"
	}
	return sig
}

// surface renders a binding package's exported API, one declaration per
// line, and reports any type gomobile cannot bind.
func surface(t *testing.T, files []file, pkg string) []string {
	t.Helper()
	declared := map[string]bool{}
	for _, f := range files {
		if f.pkg != pkg || f.test {
			continue
		}
		for _, d := range f.ast.Decls {
			if g, ok := d.(*ast.GenDecl); ok {
				for _, s := range g.Specs {
					if ts, ok := s.(*ast.TypeSpec); ok && ts.Name.IsExported() {
						declared[ts.Name.Name] = true
					}
				}
			}
		}
	}
	check := func(where string, ft *ast.FuncType) {
		for _, fl := range []*ast.FieldList{ft.Params, ft.Results} {
			if fl == nil {
				continue
			}
			for _, field := range fl.List {
				typ := strings.TrimPrefix(exprString(field.Type), "*")
				if !bindable[exprString(field.Type)] && !declared[typ] {
					t.Errorf("%s: %s uses %s, which gomobile cannot bind", pkg, where, exprString(field.Type))
				}
			}
		}
		if ft.TypeParams != nil {
			t.Errorf("%s: %s is generic, which gomobile cannot bind", pkg, where)
		}
		// gomobile binds a result of T, error, or (T, error) only.
		if res := fields(ft.Results); len(res) > 2 || (len(res) == 2 && !strings.HasSuffix(res[1], "error")) {
			t.Errorf("%s: %s returns (%s); gomobile binds only T, error, or (T, error)", pkg, where, strings.Join(res, ", "))
		}
	}
	var lines []string
	for _, f := range files {
		if f.pkg != pkg || f.test {
			continue
		}
		for _, d := range f.ast.Decls {
			switch x := d.(type) {
			case *ast.FuncDecl:
				if !x.Name.IsExported() {
					continue
				}
				name := x.Name.Name
				if x.Recv != nil {
					recv := exprString(x.Recv.List[0].Type)
					if !declared[strings.TrimPrefix(recv, "*")] {
						continue
					}
					name = "(" + recv + ") " + name
				}
				check(name, x.Type)
				lines = append(lines, "func "+signature(name, x.Type))
			case *ast.GenDecl:
				for _, s := range x.Specs {
					switch spec := s.(type) {
					case *ast.TypeSpec:
						if !spec.Name.IsExported() {
							continue
						}
						if spec.TypeParams != nil {
							t.Errorf("%s: type %s is generic, which gomobile cannot bind", pkg, spec.Name.Name)
						}
						switch tt := spec.Type.(type) {
						case *ast.InterfaceType:
							var methods []string
							for _, m := range tt.Methods.List {
								if ft, ok := m.Type.(*ast.FuncType); ok {
									check(spec.Name.Name+"."+m.Names[0].Name, ft)
									methods = append(methods, "\n  "+signature(m.Names[0].Name, ft))
								} else {
									t.Errorf("%s: interface %s embeds %s", pkg, spec.Name.Name, exprString(m.Type))
								}
							}
							slices.Sort(methods)
							lines = append(lines, "type "+spec.Name.Name+" interface"+strings.Join(methods, ""))
						case *ast.StructType:
							var fieldLines []string
							for _, fld := range tt.Fields.List {
								if len(fld.Names) == 0 {
									t.Errorf("%s: struct %s embeds %s; embedded fields hide unbindable types", pkg, spec.Name.Name, exprString(fld.Type))
								}
								for _, n := range fld.Names {
									if n.IsExported() {
										if !bindable[exprString(fld.Type)] {
											t.Errorf("%s: field %s.%s has unbindable type %s", pkg, spec.Name.Name, n.Name, exprString(fld.Type))
										}
										fieldLines = append(fieldLines, "\n  "+n.Name+" "+exprString(fld.Type))
									}
								}
							}
							lines = append(lines, "type "+spec.Name.Name+" struct"+strings.Join(fieldLines, ""))
						default:
							t.Errorf("%s: exported type %s is neither a struct nor an interface", pkg, spec.Name.Name)
						}
					case *ast.ValueSpec:
						for _, n := range spec.Names {
							if n.IsExported() {
								t.Errorf("%s: exported %s; the binding exports functions and types only", pkg, n.Name)
							}
						}
					}
				}
			}
		}
	}
	slices.Sort(lines)
	return lines
}

// bindings lists every binding package and the methods only it may add on
// top of the shared engine surface.
var bindings = map[string][]string{
	"bind/ios":     {"func (*Engine) InterruptionBegan() error", "func (*Engine) InterruptionEnded() error"},
	"bind/android": {"func (*Engine) AudioFocusLost() error", "func (*Engine) AudioFocusGained() error"},
}

// TestBindingSurface checks that every binding exports only bindable
// types, matches its golden file, and shares one engine surface with the
// other bindings apart from its OS-specific methods.
func TestBindingSurface(t *testing.T) {
	files := parseModule(t)
	var shared []string
	for pkg, extra := range bindings {
		lines := surface(t, files, pkg)
		golden := filepath.Join("testdata", strings.ReplaceAll(pkg, "/", "_")+".golden")
		got := strings.Join(lines, "\n") + "\n"
		if *update {
			if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		want, err := os.ReadFile(golden)
		if err != nil {
			t.Fatalf("%s: %v (run go test ./internal/archtest -update)", pkg, err)
		}
		if got != string(want) {
			t.Errorf("%s surface changed; review, then run go test ./internal/archtest -update:\n%s", pkg, got)
		}
		common := slices.DeleteFunc(slices.Clone(lines), func(l string) bool { return slices.Contains(extra, l) })
		for _, e := range extra {
			if !slices.Contains(lines, e) {
				t.Errorf("%s: missing OS-specific method %q", pkg, e)
			}
		}
		if shared == nil {
			shared = common
		} else if !slices.Equal(shared, common) {
			t.Errorf("%s: shared engine surface differs from the other bindings:\n%s\nvs\n%s", pkg, strings.Join(common, "\n"), strings.Join(shared, "\n"))
		}
	}
	for _, f := range files {
		if strings.HasPrefix(f.pkg, "bind/") {
			if _, ok := bindings[f.pkg]; !ok {
				t.Errorf("%s: binding %s is not listed in the bindings table", f.path, f.pkg)
			}
		}
	}
}

// TestRulesCatchViolations proves the import rules reject known-bad edges,
// so a broken table cannot pass silently.
func TestRulesCatchViolations(t *testing.T) {
	cases := []struct {
		pkg, imp string
		test     bool
	}{
		{"core/recorder", module + "/driver/sqlite", false},
		{"core/recorder", "C", false},
		{"core/recorder", "github.com/brian-nunez/bkit/rdb", false},
		{"core/domain", module + "/core/port", false},
		{"api/ingest", module + "/core/domain", false},
		{"driver/sqlite", module + "/driver/fsspool", false},
		{"driver/sqlite", module + "/adapter/host", false},
		{"driver/sqlite", module + "/driver/transcribe/transcribetest", false},
		{"driver/sqlite", "C", false},
		{"adapter/host", module + "/bind/ios", false},
		{"adapter/host", "golang.org/x/mobile/bind", false},
		{"bind/ios", module + "/core/recorder", false},
		{"bind/ios", module + "/bind/android", false},
		{"server/ingest", module + "/core/domain", false},
		{"server/ingest", "github.com/aws/aws-sdk-go-v2", false},
		{"native/opus", module + "/native/whisper", false},
		{"native/opus", module + "/adapter/host", false},
		{"driver/transcribe/whisper", module + "/driver/transcribe/platform", false},
		{"driver/transcribe/whisper", module + "/driver/transcribe/transcribetest", false},
		{"server/ingest", module + "/driver/transcribe/transcribetest", true},
		{"core/recorder", module + "/driver/transcribe/transcribetest", true},
		{"native/opus/internal", module + "/native/opus", false},
	}
	for _, c := range cases {
		l, ok := layerOf(c.pkg)
		if !ok {
			t.Fatalf("%s has no layer", c.pkg)
		}
		if checkImport(file{pkg: c.pkg, test: c.test}, l, c.imp) == "" {
			t.Errorf("%s may import %s, but the rules should forbid it", c.pkg, c.imp)
		}
	}
	allowed := []struct{ pkg, imp string }{
		{"native/opus", "C"},
		{"native/opus", module + "/native/opus/internal"},
		{"driver/transcribe/whisper", module + "/driver/transcribe/whisper/internal"},
		{"driver/transcribe/platform", module + "/core/port"},
		{"adapter/host", module + "/native/opus"},
		{"server/store", "github.com/brian-nunez/bkit/rdb/drivers/postgres"},
	}
	for _, pkg := range []string{"driver/transcribe/platform", "adapter/host"} {
		l, _ := layerOf(pkg)
		if msg := checkImport(file{pkg: pkg, test: true}, l, module+"/driver/transcribe/transcribetest"); msg != "" {
			t.Errorf("%s tests should run the conformance suite: %s", pkg, msg)
		}
	}
	for _, c := range allowed {
		l, _ := layerOf(c.pkg)
		if msg := checkImport(file{pkg: c.pkg}, l, c.imp); msg != "" {
			t.Errorf("%s should import %s: %s", c.pkg, c.imp, msg)
		}
	}
}

// isEntryPoint reports whether pkg is a command: cmd/<name> at the root or
// server/cmd/<name>. Only commands may own flags, logging, and the process.
func isEntryPoint(pkg string) bool {
	return strings.HasPrefix(pkg, "cmd/") || strings.HasPrefix(pkg, "server/cmd/")
}
