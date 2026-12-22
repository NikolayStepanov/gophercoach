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

	"gophercoach/internal/llm"
	"gophercoach/internal/tasks"
)

//go:embed prompts/tutor.txt
var tutorPrompt string

//go:embed prompts/hint.txt
var hintPrompt string

//go:embed prompts/comprehension.txt
var comprehensionPrompt string

//go:embed prompts/classify.txt
var classifyPrompt string

var codeBlockRe = regexp.MustCompile("(?s)```(?:go|golang)?\\s*\\n(.*?)```")

// Guardrail блокирует ответы LLM, содержащие готовую реализацию функций задания.
type Guardrail struct {
	requiredByTask map[string]map[string]bool
	refTokens      map[string]map[string][]string
	fallback       map[string]bool
}

// NewGuardrail строит фильтр на основе обязательных сигнатур и токенов эталонных
// решений из реестра заданий (эталоны хранятся на сервере, не в репозитории).
func NewGuardrail(reg *tasks.Registry) *Guardrail {
	g := &Guardrail{
		requiredByTask: make(map[string]map[string]bool),
		refTokens:      make(map[string]map[string][]string),
		fallback:       make(map[string]bool),
	}
	for _, task := range reg.List() {
		required := make(map[string]bool)
		for _, fn := range task.Meta.RequiredFunctions {
			required[fn.Name] = true
		}
		if task.Reference != "" {
			if tokens := parseReference(task.Reference); tokens != nil {
				g.refTokens[task.Meta.ID] = tokens
				if task.Meta.Mode == tasks.ModeStdio {
					for name := range tokens {
						required[name] = true
					}
				}
			}
		}
		if len(required) == 0 && task.Meta.Mode == tasks.ModeStdio {
			g.fallback[task.Meta.ID] = true
		}
		g.requiredByTask[task.Meta.ID] = required
	}
	return g
}

// parseReference извлекает токены тел функций из эталонного решения.
func parseReference(code string) map[string][]string {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "ref.go", code, 0)
	if err != nil {
		return nil
	}
	tokens := make(map[string][]string)
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Body != nil {
			tokens[fn.Name.Name] = tokenizeNode(fset, fn.Body)
		}
	}
	if len(tokens) == 0 {
		return nil
	}
	return tokens
}

// IsSafe проверяет, не содержит ли текст реализацию обязательных функций задания.
func (g *Guardrail) IsSafe(taskID, text string) bool {
	required, ok := g.requiredByTask[taskID]
	if !ok {
		return true
	}

	for _, block := range extractCodeBlocks(text) {
		if !g.isBlockSafe(taskID, required, block) {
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

func (g *Guardrail) isBlockSafe(taskID string, required map[string]bool, block string) bool {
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
		if g.fallback[taskID] && fn.Name.Name == "main" && len(fn.Body.List) > 2 {
			return false
		}
		if !required[fn.Name.Name] {
			continue
		}
		if len(fn.Body.List) > 2 {
			return false
		}
		toks := tokenizeNode(fset, fn.Body)
		if len(toks) >= 12 && containment(toks, g.refTokens[taskID][fn.Name.Name]) > 0.6 {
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
func (g *Guardrail) Enforce(ctx context.Context, client llm.Client, task *tasks.Task, messages []llm.Message, reply string) (string, error) {
	if g.IsSafe(task.Meta.ID, reply) {
		return reply, nil
	}
	slog.Warn("guardrail blocked LLM response containing solution code", "task_id", task.Meta.ID)

	retryMsgs := append(append([]llm.Message(nil), messages...),
		llm.Message{Role: llm.RoleAssistant, Content: reply},
		llm.Message{Role: llm.RoleUser, Content: "Твой предыдущий ответ содержал готовую реализацию функций задания. Перепиши ответ строго без кода функций задания: только словесное объяснение, формулы или обобщённые шаги и один наводящий вопрос."},
	)
	retried, err := client.Chat(ctx, retryMsgs)
	if err == nil && g.IsSafe(task.Meta.ID, retried) {
		return retried, nil
	}
	return "Давай разберёмся по шагам, без готового кода. Посмотри на формулы в условии задания и сравни их со своей реализацией: какой шаг вычисления или обновления параметров вызывает у тебя затруднение? Опиши своими словами, что должен делать этот шаг.", nil
}
