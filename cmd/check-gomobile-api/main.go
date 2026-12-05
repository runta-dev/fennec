// check-gomobile-api fails when the iPhone app calls a FennecCore function or
// method that package mobile no longer exports.
//
// The app reaches Go through gomobile, so nothing in Go refers to that API:
// dead-code tools see it as unused, and a removal is only caught when Xcode
// builds the app (961d7a8d removed Auth.WaitForChange, which Swift calls as
// wait(forChange:)). This reads both sides as text, so it runs anywhere
// `make check` does:
//
//   - Swift calls a package function as FennecmobileName(…): mobile needs a
//     function or type Name.
//   - Swift calls a method on a value it declares as FennecmobileType, as
//     value.name(…). gomobile names the Objective-C selector after the Go
//     method with its first letter lowered, and Swift may split a leading
//     preposition off into the first argument's label: wait(forChange:) is
//     waitForChange:, Go's WaitForChange. mobile needs that method on Type.
package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

func main() {
	problems, checked, err := check(".")
	if err != nil {
		fmt.Fprintln(os.Stderr, "check-gomobile-api:", err)
		os.Exit(1)
	}
	for _, problem := range problems {
		fmt.Fprintln(os.Stderr, problem)
	}
	if len(problems) > 0 {
		fmt.Fprintf(os.Stderr, "check-gomobile-api: %d Swift call(s) to FennecCore API that mobile/ does not export\n", len(problems))
		os.Exit(1)
	}
	if len(os.Args) > 1 && os.Args[1] == "-v" {
		fmt.Printf("check-gomobile-api: %d Swift calls into FennecCore, all exported by mobile/\n", checked)
	}
}

// api is what package mobile exports to Swift.
type api struct {
	funcs   map[string]bool            // package functions and types
	methods map[string]map[string]bool // type -> exported methods
}

func goAPI(dir string) (api, error) {
	set := token.NewFileSet()
	packages, err := parser.ParseDir(set, dir, func(info fs.FileInfo) bool {
		return !strings.HasSuffix(info.Name(), "_test.go")
	}, 0)
	if err != nil {
		return api{}, err
	}
	out := api{funcs: map[string]bool{}, methods: map[string]map[string]bool{}}
	for _, pkg := range packages {
		for _, file := range pkg.Files {
			for _, decl := range file.Decls {
				switch d := decl.(type) {
				case *ast.FuncDecl:
					if !d.Name.IsExported() {
						continue
					}
					if d.Recv == nil || len(d.Recv.List) == 0 {
						out.funcs[d.Name.Name] = true
						continue
					}
					receiver := d.Recv.List[0].Type
					if star, ok := receiver.(*ast.StarExpr); ok {
						receiver = star.X
					}
					if ident, ok := receiver.(*ast.Ident); ok {
						if out.methods[ident.Name] == nil {
							out.methods[ident.Name] = map[string]bool{}
						}
						out.methods[ident.Name][d.Name.Name] = true
					}
				case *ast.GenDecl:
					for _, spec := range d.Specs {
						if t, ok := spec.(*ast.TypeSpec); ok && t.Name.IsExported() {
							out.funcs[t.Name.Name] = true
						}
					}
				}
			}
		}
	}
	if len(out.funcs) == 0 {
		return api{}, fmt.Errorf("no exported API in %s", dir)
	}
	return out, nil
}

var (
	lineComment   = regexp.MustCompile(`//[^\n]*`)
	stringLiteral = regexp.MustCompile(`"(?:[^"\\\n]|\\.)*"`)
	typedValue    = regexp.MustCompile(`\b([a-z_][A-Za-z0-9_]*)\s*:\s*Fennecmobile([A-Z][A-Za-z0-9]*)\b`)
	packageCall   = regexp.MustCompile(`\bFennecmobile([A-Z][A-Za-z0-9]*)\s*\(`)
)

// call is one Swift use of the gomobile API.
type call struct {
	line   int
	swift  string // as written: core.wait(forChange:)
	types  []string
	goName string
}

// swiftCalls finds a Swift file's calls into FennecCore.
func swiftCalls(source string) []call {
	// Blank comments and strings, keeping offsets (and so line numbers).
	blank := func(s string) string { return strings.Repeat(" ", len(s)) }
	code := lineComment.ReplaceAllStringFunc(source, blank)
	code = stringLiteral.ReplaceAllStringFunc(code, func(s string) string { return `"` + blank(s[2:]) + `"` })
	line := func(offset int) int { return strings.Count(code[:offset], "\n") + 1 }

	var calls []call
	for _, m := range packageCall.FindAllStringSubmatchIndex(code, -1) {
		name := code[m[2]:m[3]]
		calls = append(calls, call{line: line(m[0]), swift: "Fennecmobile" + name + "(…)", goName: name})
	}
	values := map[string][]string{}
	for _, m := range typedValue.FindAllStringSubmatch(code, -1) {
		if !contains(values[m[1]], m[2]) {
			values[m[1]] = append(values[m[1]], m[2])
		}
	}
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		method := regexp.MustCompile(`\b` + regexp.QuoteMeta(name) + `[?!]?\.([a-z][A-Za-z0-9]*)\s*\(\s*(?:([A-Za-z_][A-Za-z0-9_]*)\s*:([^:]|$))?`)
		for _, m := range method.FindAllStringSubmatchIndex(code, -1) {
			member := code[m[2]:m[3]]
			label := ""
			if m[4] >= 0 {
				label = code[m[4]:m[5]]
			}
			goName, swift := selectorName(member, label), name+"."+member+"("
			if label != "" && label != "error" && label != "_" {
				swift += label + ":"
			}
			calls = append(calls, call{line: line(m[0]), swift: swift + ")", types: values[name], goName: goName})
		}
	}
	return calls
}

// selectorName is the Go method behind a Swift call: the member name, plus
// the first argument's label when Swift split it off the selector, with the
// first letter raised. An error label is gomobile's NSError** argument.
func selectorName(member, label string) string {
	name := member
	if label != "" && label != "error" && label != "_" {
		name += upperFirst(label)
	}
	return upperFirst(name)
}

func upperFirst(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}

func contains(list []string, s string) bool {
	for _, item := range list {
		if item == s {
			return true
		}
	}
	return false
}

func check(root string) ([]string, int, error) {
	exported, err := goAPI(filepath.Join(root, "mobile"))
	if err != nil {
		return nil, 0, err
	}
	var problems []string
	checked := 0
	err = filepath.WalkDir(filepath.Join(root, "ios"), func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			switch entry.Name() {
			case "Frameworks", "build", "DerivedData", ".build":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".swift") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		relative, _ := filepath.Rel(root, path)
		for _, c := range swiftCalls(string(data)) {
			checked++
			if missing := exported.missing(c); missing != "" {
				problems = append(problems, fmt.Sprintf("%s:%d: %s needs %s in mobile/", relative, c.line, c.swift, missing))
			}
		}
		return nil
	})
	return problems, checked, err
}

// missing names the Go declaration a call needs and mobile lacks, or "".
func (a api) missing(c call) string {
	if c.types == nil {
		if a.funcs[c.goName] {
			return ""
		}
		return "func " + c.goName
	}
	for _, t := range c.types {
		if a.methods[t][c.goName] {
			return ""
		}
	}
	return "(*" + strings.Join(c.types, " or *") + ")." + c.goName
}
