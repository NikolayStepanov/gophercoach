package runner

import (
	"bytes"
	"context"
	"fmt"
	"sort"
	"strings"

	"gophercoach/internal/tasks"
)

// normalizeOutput приводит вывод к каноническому виду: CRLF -> LF,
// удаление пустых строк в конце, один завершающий перевод строки.
func normalizeOutput(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	lines := strings.Split(s, "\n")
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines, "\n") + "\n"
}

// compareStdio сравнивает вывод студента с ожидаемым по режиму задания:
// exact, multiset или валидатор (задачи с неуникальным ответом).
func compareStdio(task *tasks.Task, test tasks.StdioTest, got string) error {
	if name := task.Meta.Validator; name != "" {
		validate, ok := stdioValidators[name]
		if !ok {
			return fmt.Errorf("неизвестный валидатор %q", name)
		}
		if err := validate(test.Input, got); err != nil {
			return err
		}
		return nil
	}
	if task.Meta.Compare == "multiset" {
		if sortedLines(normalizeOutput(got)) != sortedLines(normalizeOutput(test.Output)) {
			return fmt.Errorf("мультимножество строк вывода не совпало с эталоном")
		}
		return nil
	}
	if normalizeOutput(got) != normalizeOutput(test.Output) {
		return fmt.Errorf("вывод не совпал с эталоном")
	}
	return nil
}

func sortedLines(s string) string {
	lines := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	sort.Strings(lines)
	return strings.Join(lines, "\n") + "\n"
}

// StdioValidator проверяет вывод по входным данным без эталонного ответа.
type StdioValidator func(input, output string) error

var stdioValidators = map[string]StdioValidator{
	tasks.ValidatorRobots: validateRobotsRoutes,
	tasks.ValidatorMarks:  validateMarksChoice,
}

// stdioOutcome — результат прогона одного теста stdin/stdout.
type stdioOutcome struct {
	stdout   string
	stderr   string
	exitCode int
	timedOut bool
}

// limitedBuffer ограничивает объём захватываемого вывода.
type limitedBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.limit <= 0 {
		b.limit = 1024 * 1024
	}
	room := b.limit - b.buf.Len()
	if room <= 0 {
		return len(p), nil
	}
	if len(p) > room {
		p = p[:room]
	}
	n, _ := b.buf.Write(p) // bytes.Buffer.Write не возвращает ошибку.
	return n, nil
}

func (b *limitedBuffer) String() string { return b.buf.String() }

func testTimeLimitMs(task *tasks.Task) int {
	if task.Meta.TimeLimitMs > 0 {
		return task.Meta.TimeLimitMs
	}
	return tasks.DefaultTimeLimitMs
}

// summarizeStdio сводит исходы прогонов в структурированный результат проверки.
// Тестирование останавливается на первом упавшем тесте: в результат попадает
// только он, Passed — число тестов, прошедших до остановки, Total — размер
// всего набора (outcomes может быть короче набора из-за досрочного останова).
func summarizeStdio(checkCtx context.Context, task *tasks.Task, outcomes []stdioOutcome) *TestResult {
	passed := 0
	status := StatusPassed
	var failed []string
	var problems []string
	var cases []FailedCase
	for i, outcome := range outcomes {
		test := task.StdioTests[i]
		reason, bad := stdioFailureReason(task, test, outcome)
		if !bad {
			passed++
			continue
		}
		switch {
		case outcome.timedOut:
			status = StatusTimeout
		case outcome.exitCode != 0:
			status = StatusRuntimeError
		default:
			status = StatusFailed
		}
		failed = append(failed, test.Name)
		problems = append(problems, reason)
		cases = append(cases, failedCase(i, test, outcome))
		break
	}
	if checkCtx.Err() != nil {
		status = StatusTimeout
	}
	var output string
	if len(problems) > 0 {
		output = truncateOutput(strings.Join(problems, "\n"), 8192)
	}
	return &TestResult{
		Status:      status,
		Passed:      passed,
		Total:       len(task.StdioTests),
		FailedTests: failed,
		Output:      output,
		FailedCases: cases,
	}
}

// stdioFailureReason оценивает исход прогона одного теста stdin/stdout:
// возвращает текстовую причину и флаг падения. Сравнение вывода выполняется
// только для программ, завершившихся с нулевым кодом.
func stdioFailureReason(task *tasks.Task, test tasks.StdioTest, outcome stdioOutcome) (string, bool) {
	switch {
	case outcome.timedOut:
		return fmt.Sprintf("тест %s: превышен лимит времени (%d мс)", test.Name, testTimeLimitMs(task)), true
	case outcome.exitCode != 0:
		reason := fmt.Sprintf("программа завершилась с кодом %d", outcome.exitCode)
		if first := firstLine(outcome.stderr); first != "" {
			reason += ": " + first
		}
		return "тест " + test.Name + ": " + reason, true
	default:
		if err := compareStdio(task, test, outcome.stdout); err != nil {
			return fmt.Sprintf("тест %s: %v", test.Name, err), true
		}
		return "", false
	}
}

// stdioTestStage формирует этап «тесты» по итоговому статусу stdio-прогона.
func stdioTestStage(res *TestResult) StageResult {
	stage := StageResult{Name: "test", Status: StageOK, Detail: fmt.Sprintf("%d/%d тестов", res.Passed, res.Total)}
	if res.Status != StatusPassed {
		stage.Status = StageFailed
	}
	return stage
}

// failedCaseLimit — предел хранения полей упавшего теста. Детали нужны только
// для короткого inline-показа (до ~30 строк); полные вход и эталон студент
// скачивает отдельными файлами с сервера.
const failedCaseLimit = 4 * 1024

func failedCase(index int, test tasks.StdioTest, outcome stdioOutcome) FailedCase {
	return FailedCase{
		Index:    index,
		Name:     test.Name,
		Input:    truncateOutput(test.Input, failedCaseLimit),
		Expected: truncateOutput(test.Output, failedCaseLimit),
		Actual:   truncateOutput(outcome.stdout, failedCaseLimit),
	}
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return strings.TrimSpace(line)
}
