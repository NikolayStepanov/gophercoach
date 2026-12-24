package tasks

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fixtureRegistry(t *testing.T) *Registry {
	t.Helper()
	reg, err := New(Options{Dir: filepath.Join("..", "..", "testdata", "tasks")})
	if err != nil {
		t.Fatal(err)
	}
	return reg
}

func TestRegistryLoadsFixtureTasks(t *testing.T) {
	reg := fixtureRegistry(t)
	if got := len(reg.List()); got != 8 {
		t.Fatalf("expected 8 fixture tasks, got %d", got)
	}
	for _, task := range reg.List() {
		if strings.TrimSpace(task.Theory) == "" {
			t.Fatalf("task %s must include theory.md for learning agents", task.Meta.ID)
		}
	}
	sections := reg.Sections()
	want := []Section{SectionLab, SectionTraining, SectionContest}
	if len(sections) != len(want) {
		t.Fatalf("expected sections %v, got %v", want, sections)
	}
	for i := range want {
		if sections[i] != want[i] {
			t.Fatalf("expected sections %v, got %v", want, sections)
		}
	}
	if def := reg.Default(SectionLab); def == nil || def.Meta.ID != "gradient_descent" {
		t.Fatalf("unexpected default lab task: %+v", def)
	}
	if got := len(reg.ListBySection(SectionTraining)); got != 6 {
		t.Fatalf("expected 6 training tasks, got %d", got)
	}
	twoSum, err := reg.Get("two_sum")
	if err != nil {
		t.Fatal(err)
	}
	if len(twoSum.StdioTests) != 3 || twoSum.StdioTests[0].Name != "1" {
		t.Fatalf("unexpected stdio tests: %+v", twoSum.StdioTests)
	}
	if !twoSum.Ready() {
		t.Fatal("two_sum fixture must be ready")
	}
}

func TestRegistryMarksIncompleteStdioTask(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(dir, "task_x"), 0o750); err != nil {
		t.Fatal(err)
	}
	write("task_x/meta.yaml", "id: task_x\nsection: contest\nmode: stdio\ncompare: exact\ntitle: X\n")
	write("task_x/task.md", "# X\n")
	write("task_x/template.go", "package main\nfunc main() {}\n")

	reg, err := New(Options{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	task, err := reg.Get("task_x")
	if err != nil {
		t.Fatal(err)
	}
	if task.Ready() {
		t.Fatal("task without tests must not be ready")
	}
	if incomplete := reg.Incomplete(); len(incomplete) != 1 || incomplete[0] != "task_x" {
		t.Fatalf("unexpected incomplete list: %v", incomplete)
	}
}

func TestRegistryRejectsBrokenTasks(t *testing.T) {
	cases := map[string]struct {
		meta  string
		files map[string]string
	}{
		"id mismatch": {
			meta:  "id: other\nsection: lab\nmode: functions\ntitle: X\nrequired_functions:\n  - name: F\n    params: []\n    results: []\n",
			files: map[string]string{"task_a/solution_test.go": "package main\n"},
		},
		"unknown mode": {
			meta: "id: task_a\nmode: weird\ntitle: X\n",
		},
		"unknown compare": {
			meta: "id: task_a\nmode: stdio\ncompare: fuzzy\ntitle: X\n",
		},
		"unknown validator": {
			meta: "id: task_a\nmode: stdio\nvalidator: bogus\ntitle: X\n",
		},
		"functions without tests": {
			meta: "id: task_a\nmode: functions\ntitle: X\nrequired_functions:\n  - name: F\n    params: []\n    results: []\n",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.MkdirAll(filepath.Join(dir, "task_a"), 0o750); err != nil {
				t.Fatal(err)
			}
			write := func(rel, content string) {
				if err := os.WriteFile(filepath.Join(dir, rel), []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			write("task_a/meta.yaml", tc.meta)
			write("task_a/task.md", "# X\n")
			write("task_a/template.go", "package main\nfunc main() {}\n")
			for rel, content := range tc.files {
				write(rel, content)
			}
			if _, err := New(Options{Dir: dir}); err == nil {
				t.Fatal("expected registry load error")
			}
		})
	}
}
