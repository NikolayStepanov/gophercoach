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
func summarizeStdio(checkCtx context.Context, task *tasks.Task, outcomes []stdioOutcome) *TestResult {
	passed := 0
	var failed []string
	var problems []string
	for i, outcome := range outcomes {
		test := task.StdioTests[i]
		switch {
		case outcome.timedOut:
			failed = append(failed, test.Name)
			problems = append(problems, fmt.Sprintf("тест %s: превышен лимит времени (%d мс)", test.Name, testTimeLimitMs(task)))
		case outcome.exitCode != 0:
			failed = append(failed, test.Name)
			reason := fmt.Sprintf("программа завершилась с кодом %d", outcome.exitCode)
			if first := firstLine(outcome.stderr); first != "" {
				reason += ": " + first
			}
			problems = append(problems, "тест "+test.Name+": "+reason)
		default:
			if err := compareStdio(task, test, outcome.stdout); err != nil {
				failed = append(failed, test.Name)
				problems = append(problems, fmt.Sprintf("тест %s: %v", test.Name, err))
			} else {
				passed++
			}
		}
	}
	status := StatusPassed
	if len(failed) > 0 {
		status = StatusFailed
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
		Total:       len(outcomes),
		FailedTests: failed,
		Output:      output,
	}
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return strings.TrimSpace(line)
}
