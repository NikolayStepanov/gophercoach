package report

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"text/template"

	"gophercoach/internal/runner"
	"gophercoach/internal/storage"
	"gophercoach/internal/tasks"
)

// Generator формирует Markdown-отчёты о работе студентов в каталоге results/.
type Generator struct {
	store      *storage.Store
	registry   *tasks.Registry
	resultsDir string
}

// NewGenerator создаёт генератор отчётов.
func NewGenerator(store *storage.Store, registry *tasks.Registry, resultsDir string) *Generator {
	return &Generator{store: store, registry: registry, resultsDir: resultsDir}
}

// Path возвращает путь к файлу отчёта, проверяя формат идентификатора студента.
func (g *Generator) Path(studentCode, taskID string) (string, error) {
	if !storage.CodeRegexp.MatchString(studentCode) {
		return "", fmt.Errorf("invalid student code %q", studentCode)
	}
	if _, err := g.registry.Get(taskID); err != nil {
		return "", fmt.Errorf("get task: %w", err)
	}
	return filepath.Join(g.resultsDir, studentCode, taskID, "report.md"), nil
}

// Generate пересоздаёт отчёт по последним попыткам, диалогу и оценке преподавателя.
func (g *Generator) Generate(ctx context.Context, studentCode, taskID string) error {
	outPath, err := g.Path(studentCode, taskID)
	if err != nil {
		return err
	}
	task, err := g.registry.Get(taskID)
	if err != nil {
		return fmt.Errorf("get task: %w", err)
	}

	attempts, err := g.store.ListAttempts(ctx, studentCode, taskID)
	if err != nil {
		return fmt.Errorf("list attempts: %w", err)
	}
	state, err := g.store.GetDialogState(ctx, studentCode, taskID)
	if err != nil {
		return fmt.Errorf("get dialog state: %w", err)
	}
	sum, err := g.store.GetStudentSummary(ctx, studentCode, taskID)
	if errors.Is(err, storage.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("get student summary: %w", err)
	}

	data := buildViewData(task, sum, state, attempts)
	var buf bytes.Buffer
	if err := reportTemplate.Execute(&buf, data); err != nil {
		return fmt.Errorf("render report: %w", err)
	}

	if err := os.MkdirAll(filepath.Dir(outPath), 0o750); err != nil {
		return fmt.Errorf("create report dir: %w", err)
	}
	tmp := outPath + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o600); err != nil {
		return fmt.Errorf("write report: %w", err)
	}
	if err := os.Rename(tmp, outPath); err != nil {
		return fmt.Errorf("rename report: %w", err)
	}
	return nil
}

type attemptRow struct {
	Num       int
	CreatedAt string
	Status    string
	Passed    int
	Total     int
	LintCount int
	HintLevel string
	Output    string
}

type comprehensionRow struct {
	Num      int
	Question string
	Answer   string
	Feedback string
}

type viewData struct {
	StudentCode           string
	TaskTitle             string
	TaskID                string
	UpdatedAt             string
	StatusLabel           string
	AttemptsCount         int
	SuccessInfo           string
	Rows                  []attemptRow
	ComprehensionProgress string
	Comprehension         []comprehensionRow
	Question              string
	Answer                string
	Feedback              string
	Grade                 string
	Comment               string
	FinalCode             string
}

func buildViewData(task *tasks.Task, sum *storage.StudentSummary, st *storage.DialogState, attempts []*storage.Attempt) viewData {
	data := viewData{
		StudentCode:   sum.StudentCode,
		TaskTitle:     task.Meta.ShortTitle,
		TaskID:        task.Meta.ID,
		UpdatedAt:     sum.UpdatedAt.Local().Format("2006-01-02 15:04:05"),
		StatusLabel:   statusLabel(sum.Status),
		AttemptsCount: sum.Attempts,
		SuccessInfo:   "пока нет",
		Grade:         sum.Grade,
		Comment:       sum.Comment,
		Question:      st.ComprehensionQuestion,
		Answer:        st.ComprehensionAnswer,
		Feedback:      st.ComprehensionFeedback,
	}
	data.Comprehension = buildComprehensionRows(st)
	data.ComprehensionProgress = fmt.Sprintf("%d из 3", len(data.Comprehension))
	if data.Grade == "" {
		data.Grade = "_не выставлена_"
	}
	if data.Comment == "" {
		data.Comment = "—"
	}
	if data.Question == "" {
		data.Question = "—"
	}
	if data.Answer == "" {
		data.Answer = "—"
	}
	if data.Feedback == "" {
		data.Feedback = "—"
	}

	hintNames := map[int]string{1: "1 (концептуальная)", 2: "2 (конкретный шаг)", 3: "3 (псевдокод)"}
	hintLevel := 1
	for i, a := range attempts {
		if a.Status != "passed" && i > 0 && hintLevel < 3 {
			hintLevel++
		}
		hintStr := "—"
		if a.Status != "passed" {
			hintStr = hintNames[hintLevel]
		}
		row := attemptRow{
			Num:       i + 1,
			CreatedAt: a.CreatedAt.Local().Format("2006-01-02 15:04:05"),
			Status:    runner.VerdictCode(a.Status) + " — " + statusLabel(string(a.Status)),
			Passed:    a.PassedTests,
			Total:     a.TotalTests,
			LintCount: len(a.LintWarnings),
			HintLevel: hintStr,
		}
		if a.Status != "passed" {
			row.Output = summarizeFailure(a)
		}
		data.Rows = append(data.Rows, row)
		if a.Status == "passed" {
			data.SuccessInfo = fmt.Sprintf("№%d (%s)", i+1, row.CreatedAt)
		}
		data.FinalCode = a.Code
	}
	if data.FinalCode == "" {
		data.FinalCode = task.Template
	}
	return data
}

func buildComprehensionRows(st *storage.DialogState) []comprehensionRow {
	records := st.ComprehensionHistory
	if len(records) == 0 && st.ComprehensionQuestion != "" && st.ComprehensionAnswer != "" && st.ComprehensionFeedback != "" {
		records = []storage.ComprehensionRecord{{
			Question: st.ComprehensionQuestion,
			Answer:   st.ComprehensionAnswer,
			Feedback: st.ComprehensionFeedback,
		}}
	}
	rows := make([]comprehensionRow, 0, len(records))
	for i, record := range records {
		rows = append(rows, comprehensionRow{
			Num:      i + 1,
			Question: defaultDash(record.Question),
			Answer:   defaultDash(record.Answer),
			Feedback: defaultDash(record.Feedback),
		})
	}
	return rows
}

func defaultDash(value string) string {
	if strings.TrimSpace(value) == "" {
		return "—"
	}
	return value
}

// statusLabel возвращает человекочитаемое название вердикта; not_started — не статус раннера.
func statusLabel(status string) string {
	if status == "not_started" {
		return "Не начата"
	}
	return runner.VerdictLabel(runner.Status(status))
}

func summarizeFailure(a *storage.Attempt) string {
	var failed []string
	for line := range strings.SplitSeq(a.Output, "\n") {
		line = strings.TrimSpace(line)
		if rest, ok := strings.CutPrefix(line, "--- FAIL:"); ok {
			if idx := strings.Fields(rest); len(idx) > 0 {
				failed = append(failed, idx[0])
			}
		}
	}
	if len(failed) > 0 {
		return "Упавшие тесты: " + strings.Join(failed, ", ")
	}
	firstLine, _, _ := strings.Cut(a.Output, "\n")
	if firstLine = strings.TrimSpace(firstLine); firstLine != "" {
		return firstLine
	}
	return string(a.Status)
}

var reportTemplate = template.Must(template.New("report.md").Parse(`# Отчёт о проделанной работе студента

- **Идентификатор студента:** ` + "`{{.StudentCode}}`" + `
- **Задание:** {{.TaskTitle}} (` + "`{{.TaskID}}`" + `)
- **Дата последнего обновления:** {{.UpdatedAt}}
- **Технический статус:** {{.StatusLabel}}
- **Всего попыток:** {{.AttemptsCount}}
- **Успешная попытка:** {{.SuccessInfo}}

## 1. Динамика попыток

| № | Дата и время | Статус | Пройдено тестов | Замечания линтера | Уровень подсказки |
|---|---|---|---|---|---|
{{- range .Rows}}
| {{.Num}} | {{.CreatedAt}} | ` + "`{{.Status}}`" + ` | {{.Passed}} / {{.Total}} | {{.LintCount}} | {{.HintLevel}} |
{{- end}}

## 2. Ошибки по попыткам

{{- range .Rows}}
{{- if .Output}}
- **Попытка {{.Num}}:** {{.Output}}
{{- end}}
{{- end}}

## 3. Контроль понимания

- **Прогресс:** {{.ComprehensionProgress}}
{{- range .Comprehension}}
- **Вопрос {{.Num}}:** {{.Question}}
- **Ответ студента:** {{.Answer}}
- **Оценка агента (справочно):** {{.Feedback}}
{{- end}}
{{- if not .Comprehension}}
- **Вопрос агента:** {{.Question}}
- **Ответ студента:** {{.Answer}}
- **Оценка агента (справочно):** {{.Feedback}}
{{- end}}

## 4. Оценка преподавателя

- **Оценка:** {{.Grade}}
- **Комментарий преподавателя:** {{.Comment}}

## 5. Финальный код (последняя попытка)

` + "```go\n{{.FinalCode}}\n```\n"))
