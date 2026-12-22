// Package tasks предоставляет реестр учебных заданий: лабораторных, тренировочных
// и контестных. Материалы заданий читаются с диска из каталога TASKS_DIR при
// старте сервера; секретные данные (тесты stdin/stdout и эталонные решения)
// хранятся только там и в git не коммитятся.
package tasks

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Section — раздел студенческого интерфейса.
type Section string

const (
	// SectionLab — лабораторные работы.
	SectionLab Section = "lab"
	// SectionTraining — учебные задачи раздела «Обучение».
	SectionTraining Section = "training"
	// SectionContest — задачи олимпиадного контеста (stdin/stdout).
	SectionContest Section = "contest"
)

// SectionOrder задаёт порядок разделов в интерфейсе.
var SectionOrder = []Section{SectionLab, SectionTraining, SectionContest}

// Label возвращает название раздела для интерфейса.
func (s Section) Label() string {
	switch s {
	case SectionLab:
		return "Лабораторные"
	case SectionTraining:
		return "Обучение"
	case SectionContest:
		return "Контест"
	default:
		return string(s)
	}
}

// Mode — режим автоматической проверки решения.
type Mode string

const (
	// ModeFunctions — проверка Go-функций с автотестами (go test).
	ModeFunctions Mode = "functions"
	// ModeStdio — проверка программы stdin/stdout по тестам «вход/вывод».
	ModeStdio Mode = "stdio"
)

const (
	// ValidatorRobots проверяет задачу task_04: маршруты роботов без эталонного вывода.
	ValidatorRobots = "robots"
	// ValidatorMarks проверяет задачу task_06: неуникальный ответ сверяется с оптимумом.
	ValidatorMarks = "marks"
)

// DefaultTimeLimitMs — лимит времени на один тест stdin/stdout по умолчанию.
const DefaultTimeLimitMs = 2000

var idRegexp = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// FunctionSignature описывает ожидаемые типы параметров и результатов функции задания.
type FunctionSignature struct {
	Name    string   `yaml:"name"`
	Params  []string `yaml:"params"`
	Results []string `yaml:"results"`
}

// Meta хранит метаданные задания из meta.yaml.
type Meta struct {
	ID                string              `yaml:"id"`
	Section           Section             `yaml:"section"`
	Mode              Mode                `yaml:"mode"`
	Title             string              `yaml:"title"`
	ShortTitle        string              `yaml:"short_title"`
	Goal              string              `yaml:"goal"`
	Signatures        []string            `yaml:"signatures"`
	RequiredFunctions []FunctionSignature `yaml:"required_functions"`
	Constraints       []string            `yaml:"constraints"`
	PassCriteria      string              `yaml:"pass_criteria"`
	Compare           string              `yaml:"compare"`
	Validator         string              `yaml:"validator"`
	TimeLimitMs       int                 `yaml:"time_limit_ms"`
}

// StdioTest — один тест stdin/stdout: вход и ожидаемый вывод.
type StdioTest struct {
	Name   string
	Input  string
	Output string
}

// Task объединяет метаданные, условие, шаблон, автотесты, тесты stdin/stdout
// и эталонное решение одного задания.
type Task struct {
	Meta       Meta
	Statement  string
	Theory     string
	Template   string
	TestFile   string
	Reference  string
	StdioTests []StdioTest
}

// Ready сообщает, может ли задание принимать решения на проверку.
func (t *Task) Ready() bool {
	if t.Meta.Mode == ModeStdio {
		return len(t.StdioTests) > 0
	}
	return t.TestFile != ""
}

// Registry — загруженный из каталога набор заданий.
type Registry struct {
	byID       map[string]*Task
	order      []*Task
	incomplete []string
}

// Options настраивает загрузку реестра.
type Options struct {
	// Dir — корневой каталог заданий; каждая подпапка с meta.yaml — задание.
	Dir string
}

// New загружает все задания из каталога. Отсутствующий каталог даёт пустой
// реестр (предупреждение пишет вызывающий код); битое задание — ошибку.
func New(opts Options) (*Registry, error) {
	reg := &Registry{byID: make(map[string]*Task)}
	if opts.Dir == "" {
		return reg, nil
	}
	entries, err := os.ReadDir(opts.Dir)
	if err != nil {
		if os.IsNotExist(err) {
			return reg, nil
		}
		return nil, fmt.Errorf("read tasks dir: %w", err)
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		metaPath := filepath.Join(opts.Dir, entry.Name(), "meta.yaml")
		if _, err := os.Stat(metaPath); err != nil {
			continue // не задание — пропускаем подкаталог
		}
		task, err := loadTask(opts.Dir, entry.Name())
		if err != nil {
			return nil, fmt.Errorf("load task %q: %w", entry.Name(), err)
		}
		if err := reg.add(task); err != nil {
			return nil, err
		}
	}
	sort.Slice(reg.order, func(i, j int) bool {
		return taskLess(reg.order[i], reg.order[j])
	})
	return reg, nil
}

func taskLess(a, b *Task) bool {
	if sectionRank(a.Meta.Section) != sectionRank(b.Meta.Section) {
		return sectionRank(a.Meta.Section) < sectionRank(b.Meta.Section)
	}
	return a.Meta.ID < b.Meta.ID
}

func sectionRank(s Section) int {
	for i, section := range SectionOrder {
		if s == section {
			return i
		}
	}
	return len(SectionOrder)
}

func (r *Registry) add(task *Task) error {
	if _, exists := r.byID[task.Meta.ID]; exists {
		return fmt.Errorf("duplicate task id %q", task.Meta.ID)
	}
	r.byID[task.Meta.ID] = task
	r.order = append(r.order, task)
	if !task.Ready() {
		r.incomplete = append(r.incomplete, task.Meta.ID)
	}
	return nil
}

func loadTask(root, dirName string) (*Task, error) {
	dir := filepath.Join(root, dirName)
	read := func(name string) (string, error) {
		b, err := os.ReadFile(filepath.Join(dir, name)) // #nosec G304 -- путь формируется из доверенного корня TASKS_DIR.
		if err != nil {
			return "", fmt.Errorf("read %s: %w", name, err)
		}
		return string(b), nil
	}
	readOptional := func(name string) string {
		s, err := read(name)
		if err != nil {
			return ""
		}
		return s
	}

	metaRaw, err := read("meta.yaml")
	if err != nil {
		return nil, err
	}
	var meta Meta
	dec := yaml.NewDecoder(strings.NewReader(metaRaw))
	dec.KnownFields(true)
	if decErr := dec.Decode(&meta); decErr != nil {
		return nil, fmt.Errorf("parse meta.yaml: %w", decErr)
	}
	if meta.ID != dirName {
		return nil, fmt.Errorf("meta id %q does not match directory %q", meta.ID, dirName)
	}
	if !idRegexp.MatchString(meta.ID) {
		return nil, fmt.Errorf("invalid task id %q", meta.ID)
	}
	if meta.Section == "" {
		meta.Section = SectionLab
	}
	if meta.Mode == "" {
		meta.Mode = ModeFunctions
	}
	if meta.TimeLimitMs <= 0 {
		meta.TimeLimitMs = DefaultTimeLimitMs
	}
	if meta.ShortTitle == "" {
		meta.ShortTitle = meta.Title
	}

	task := &Task{Meta: meta}
	if task.Statement, err = read("task.md"); err != nil {
		return nil, err
	}
	if statementFenceIssues(task.Statement) {
		slog.Warn("условие задания содержит небалансные code fences — Markdown отобразится сырым текстом", "task", meta.ID)
	}
	if task.Template, err = read("template.go"); err != nil {
		return nil, err
	}
	task.Theory = readOptional("theory.md")
	task.Reference = readOptional("reference.go")

	switch meta.Mode {
	case ModeFunctions:
		if task.TestFile, err = read("solution_test.go"); err != nil {
			return nil, err
		}
		if len(meta.RequiredFunctions) == 0 {
			return nil, fmt.Errorf("mode %q requires required_functions", meta.Mode)
		}
	case ModeStdio:
		if meta.Validator != "" && meta.Compare != "" {
			return nil, fmt.Errorf("validator and compare are mutually exclusive")
		}
		if meta.Validator == "" {
			if meta.Compare == "" {
				meta.Compare = "exact"
			}
			if meta.Compare != "exact" && meta.Compare != "multiset" {
				return nil, fmt.Errorf("unknown compare mode %q", meta.Compare)
			}
		} else if meta.Validator != ValidatorRobots && meta.Validator != ValidatorMarks {
			return nil, fmt.Errorf("unknown validator %q", meta.Validator)
		}
		tests, err := loadStdioTests(dir)
		if err != nil {
			return nil, err
		}
		task.StdioTests = tests
		// Задание без тестов загружается, но помечается неполным: страница
		// открывается, а отправка решения отклоняется до настройки тестов.
	default:
		return nil, fmt.Errorf("unknown mode %q", meta.Mode)
	}
	return task, nil
}

func loadStdioTests(dir string) ([]StdioTest, error) {
	testsDir := filepath.Join(dir, "tests")
	entries, err := os.ReadDir(testsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("read tests dir: %w", err)
	}
	var names []int
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		n, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue // не входной файл (например, N.a) — пропускаем
		}
		names = append(names, n)
	}
	sort.Ints(names)
	out := make([]StdioTest, 0, len(names))
	for _, n := range names {
		input, err := os.ReadFile(filepath.Join(testsDir, strconv.Itoa(n))) // #nosec G304 -- путь из доверенного корня.
		if err != nil {
			return nil, fmt.Errorf("read test %d input: %w", n, err)
		}
		answer, err := os.ReadFile(filepath.Join(testsDir, strconv.Itoa(n)+".a")) // #nosec G304 -- путь из доверенного корня.
		if err != nil {
			return nil, fmt.Errorf("read test %d answer: %w", n, err)
		}
		out = append(out, StdioTest{Name: strconv.Itoa(n), Input: string(input), Output: string(answer)})
	}
	return out, nil
}

// Get возвращает задание по идентификатору.
func (r *Registry) Get(id string) (*Task, error) {
	task, ok := r.byID[id]
	if !ok {
		return nil, fmt.Errorf("unknown task %q", id)
	}
	return task, nil
}

// List возвращает все задания в порядке секций и идентификаторов.
func (r *Registry) List() []*Task {
	return append([]*Task(nil), r.order...)
}

// ListBySection возвращает задания одного раздела.
func (r *Registry) ListBySection(section Section) []*Task {
	var out []*Task
	for _, task := range r.order {
		if task.Meta.Section == section {
			out = append(out, task)
		}
	}
	return out
}

// Sections возвращает разделы, представленные в реестре, в порядке интерфейса.
func (r *Registry) Sections() []Section {
	present := make(map[Section]bool)
	for _, task := range r.order {
		present[task.Meta.Section] = true
	}
	var out []Section
	for _, section := range SectionOrder {
		if present[section] {
			out = append(out, section)
		}
	}
	return out
}

// statementFenceIssues сообщает, что условие содержит подозрительные
// fence-ограждения: ``` внутри текстовой строки или нечётное число fence-строк.
// Такое условие рендерится как сырой Markdown.
func statementFenceIssues(statement string) bool {
	fences := 0
	for line := range strings.Lines(statement) {
		line = strings.TrimRight(line, "\r\n")
		if !strings.Contains(line, "```") {
			continue
		}
		if !strings.HasPrefix(strings.TrimLeft(line, " \t"), "```") {
			return true
		}
		fences++
	}
	return fences%2 != 0
}

// Default возвращает первое задание раздела или nil.
func (r *Registry) Default(section Section) *Task {
	for _, task := range r.order {
		if task.Meta.Section == section {
			return task
		}
	}
	return nil
}

// Incomplete возвращает идентификаторы заданий без тестов для своего режима.
func (r *Registry) Incomplete() []string {
	return append([]string(nil), r.incomplete...)
}
