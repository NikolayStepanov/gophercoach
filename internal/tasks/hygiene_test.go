package tasks

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestNoTaskSecretsInRepo защищает от случайного коммита секретных материалов
// заданий: тестов judge-формата (N.a), эталонных решений (solution.go, variants/)
// и reference.go вне фикстур. Реальные тесты и эталоны живут на сервере (TASKS_DIR).
func TestNoTaskSecretsInRepo(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return fmt.Errorf("relative path: %w", err)
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "materials", "vendor", "node_modules":
				return filepath.SkipDir
			}
			if d.Name() == "variants" {
				t.Errorf("solutions directory %s must not be committed", rel)
			}
			return nil
		}
		name := d.Name()
		inTaskFixtures := strings.HasPrefix(rel, filepath.Join("testdata", "tasks"))
		isJudgeAnswer := strings.HasSuffix(name, ".a") && !strings.HasSuffix(name, ".go")
		if (isJudgeAnswer && !inTaskFixtures) || name == "solution.go" {
			t.Errorf("secret task file %s must not be committed", rel)
		}
		if name == "reference.go" && !inTaskFixtures {
			t.Errorf("reference.go %s is allowed only under testdata/tasks fixtures", rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "testdata", "tasks")); err != nil {
		t.Fatal(err)
	}
}
