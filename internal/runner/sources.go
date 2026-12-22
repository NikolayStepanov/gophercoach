package runner

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"strings"
)

// extractTestSources возвращает исходники указанных тест-функций из файла
// автотестов задания, чтобы показать студенту только те проверки, которые упали.
func extractTestSources(testFile string, names []string) []FailedTestSource {
	if len(names) == 0 || strings.TrimSpace(testFile) == "" {
		return nil
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "solution_test.go", testFile, 0)
	if err != nil {
		return nil
	}
	want := make(map[string]bool, len(names))
	for _, name := range names {
		if base, _, ok := strings.Cut(name, "/"); ok {
			want[base] = true
		} else {
			want[name] = true
		}
	}
	var out []FailedTestSource
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name == nil || !want[fn.Name.Name] {
			continue
		}
		var buf bytes.Buffer
		if err := printer.Fprint(&buf, fset, fn); err != nil {
			continue
		}
		out = append(out, FailedTestSource{Name: fn.Name.Name, Source: truncateOutput(buf.String(), 4096)})
	}
	return out
}
