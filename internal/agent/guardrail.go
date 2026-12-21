package agent

import (
	"context"
	_ "embed"
	"go/ast"
	"go/format"
	"go/parser"
	"go/scanner"
	"go/token"
	"log/slog"
	"regexp"
	"strings"

	"gophercoach/internal/labs"
	"gophercoach/internal/llm"
)

//go:embed prompts/tutor.txt
var tutorPrompt string

//go:embed prompts/hint.txt
var hintPrompt string

//go:embed prompts/comprehension.txt
var comprehensionPrompt string

//go:embed prompts/classify.txt
var classifyPrompt string

//go:embed reference/gradient_descent.txt
var referenceCode string

var codeBlockRe = regexp.MustCompile("(?s)```(?:go|golang)?\\s*\\n(.*?)```")

// Guardrail блокирует ответы LLM, содержащие готовую реализацию функций задания.
type Guardrail struct {
	requiredByLab map[string]map[string]bool
	refTokens     map[string][]string
}

// NewGuardrail строит фильтр на основе обязательных сигнатур и токенов эталонного решения.
func NewGuardrail() *Guardrail {
	g := &Guardrail{
		requiredByLab: make(map[string]map[string]bool),
		refTokens:     make(map[string][]string),
	}
	for _, lab := range labs.List() {
		m := make(map[string]bool)
		for _, fn := range lab.Meta.RequiredFunctions {
			m[fn.Name] = true
		}
		g.requiredByLab[lab.Meta.ID] = m
	}
	if fset := token.NewFileSet(); true {
		if file, err := parser.ParseFile(fset, "ref.go", referenceCode, 0); err == nil {
			for _, decl := range file.Decls {
				if fn, ok := decl.(*ast.FuncDecl); ok && fn.Body != nil {
					g.refTokens[fn.Name.Name] = tokenizeNode(fset, fn.Body)
				}
			}
		}
	}
	return g
}

// IsSafe проверяет, не содержит ли текст реализацию обязательных функций лабораторной.
func (g *Guardrail) IsSafe(labID, text string) bool {
	required, ok := g.requiredByLab[labID]
	if !ok {
		return true
	}

	blocks := extractCodeBlocks(text)
	for _, block := range blocks {
		if !g.isBlockSafe(required, block) {
			return false
		}
	}
	return true
}

func extractCodeBlocks(text string) []string {
	var blocks []string
	for _, match := range codeBlockRe.FindAllStringSubmatch(text, -1) {
		blocks = append(blocks, match[1])
	}
	trimmed := strings.TrimSpace(text)
	if len(blocks) == 0 && strings.Contains(trimmed, "func ") {
		blocks = append(blocks, trimmed)
	}
	return blocks
}

func (g *Guardrail) isBlockSafe(required map[string]bool, block string) bool {
	if strings.TrimSpace(block) == "" {
		return true
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "snippet.go", block, 0)
	if err != nil {
		file, err = parser.ParseFile(fset, "snippet.go", "package main\n"+block, 0)
		if err != nil {
			return true
		}
	}

	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		if !required[fn.Name.Name] {
			continue
		}
		if len(fn.Body.List) > 2 {
			return false
		}
		toks := tokenizeNode(fset, fn.Body)
		if len(toks) >= 12 && containment(toks, g.refTokens[fn.Name.Name]) > 0.6 {
			return false
		}
	}
	return true
}

func tokenizeNode(fset *token.FileSet, node ast.Node) []string {
	var buf strings.Builder
	if err := format.Node(&buf, fset, node); err != nil {
		return nil
	}
	src := buf.String()
	toks := make([]string, 0, 64)
	var sc scanner.Scanner
	file := token.NewFileSet().AddFile("snippet.go", -1, len(src))
	sc.Init(file, []byte(src), nil, 0)
	for {
		_, tok, lit := sc.Scan()
		if tok == token.EOF {
			break
		}
		if tok == token.COMMENT || tok == token.SEMICOLON {
			continue
		}
		if lit != "" {
			toks = append(toks, tok.String()+":"+lit)
		} else {
			toks = append(toks, tok.String())
		}
	}
	return toks
}

func containment(sub, ref []string) float64 {
	if len(sub) == 0 || len(ref) == 0 {
		return 0
	}
	counts := make(map[string]int, len(ref))
	for _, t := range ref {
		counts[t]++
	}
	hits := 0
	for _, t := range sub {
		if counts[t] > 0 {
			hits++
			counts[t]--
		}
	}
	return float64(hits) / float64(len(sub))
}

// Enforce возвращает безопасный ответ, запрашивая переписывание или подставляя заглушку при утечке кода.
func (g *Guardrail) Enforce(ctx context.Context, client llm.Client, lab *labs.Lab, messages []llm.Message, reply string) (string, error) {
	if g.IsSafe(lab.Meta.ID, reply) {
		return reply, nil
	}
	slog.Warn("guardrail blocked LLM response containing solution code", "lab_id", lab.Meta.ID)

	retryMsgs := append(append([]llm.Message(nil), messages...),
		llm.Message{Role: llm.RoleAssistant, Content: reply},
		llm.Message{Role: llm.RoleUser, Content: "Твой предыдущий ответ содержал готовую реализацию функций задания. Перепиши ответ строго без кода функций задания: только словесное объяснение, формулы или обобщённые шаги и один наводящий вопрос."},
	)
	retried, err := client.Chat(ctx, retryMsgs)
	if err == nil && g.IsSafe(lab.Meta.ID, retried) {
		return retried, nil
	}
	return "Давай разберёмся по шагам, без готового кода. Посмотри на формулы в условии задания и сравни их со своей реализацией: какой шаг вычисления или обновления параметров вызывает у тебя затруднение? Опиши своими словами, что должен делать этот шаг.", nil
}
