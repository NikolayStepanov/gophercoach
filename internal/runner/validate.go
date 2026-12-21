package runner

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"strconv"
	"strings"

	"gophercoach/internal/labs"
)

var forbiddenImports = map[string]bool{
	"os/exec":   true,
	"net":       true,
	"net/http":  true,
	"syscall":   true,
	"unsafe":    true,
	"plugin":    true,
	"os/signal": true,
}

// Validate проверяет размер, пакет, импорты и сигнатуры функций до компиляции.
func Validate(code string, lab *labs.Lab) error {
	if code == "" {
		return fmt.Errorf("файл решения пуст")
	}
	if len(code) > MaxCodeSize {
		return fmt.Errorf("размер файла %d байт превышает лимит %d байт", len(code), MaxCodeSize)
	}

	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "solution.go", code, parser.AllErrors)
	if err != nil {
		return fmt.Errorf("синтаксическая ошибка: %w", err)
	}

	if file.Name.Name != "main" {
		return fmt.Errorf("ожидается пакет main, найден пакет %s", file.Name.Name)
	}

	for _, imp := range file.Imports {
		path, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		if forbiddenImports[path] {
			return fmt.Errorf("импорт пакета %q запрещён в учебном решении", path)
		}
	}

	funcs := make(map[string]*ast.FuncDecl)
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil {
			funcs[fn.Name.Name] = fn
		}
	}

	for _, req := range lab.Meta.RequiredFunctions {
		fn, ok := funcs[req.Name]
		if !ok {
			return fmt.Errorf("не найдена обязательная функция %s", req.Name)
		}
		params := flattenFieldTypes(fset, fn.Type.Params)
		results := flattenFieldTypes(fset, fn.Type.Results)
		if !equalStrings(params, req.Params) || !equalStrings(results, req.Results) {
			return fmt.Errorf("сигнатура функции %s не совпадает с требуемой: %s", req.Name, strings.Join(lab.Meta.Signatures, "; "))
		}
	}

	return nil
}

func flattenFieldTypes(fset *token.FileSet, fields *ast.FieldList) []string {
	if fields == nil {
		return nil
	}
	var out []string
	for _, field := range fields.List {
		var buf bytes.Buffer
		if err := printer.Fprint(&buf, fset, field.Type); err != nil {
			continue
		}
		typeStr := buf.String()
		count := len(field.Names)
		if count == 0 {
			count = 1
		}
		for i := 0; i < count; i++ {
			out = append(out, typeStr)
		}
	}
	return out
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
