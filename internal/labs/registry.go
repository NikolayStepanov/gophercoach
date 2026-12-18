package labs

import (
	"embed"
	"fmt"
	"sort"
	"sync"

	"gopkg.in/yaml.v3"
)

//go:embed testdata/gradient_descent/meta.yaml testdata/gradient_descent/task.md testdata/gradient_descent/theory.md testdata/gradient_descent/template.go testdata/gradient_descent/solution_test.go
var labFiles embed.FS

// FunctionSignature описывает ожидаемые типы параметров и результатов функции задания.
type FunctionSignature struct {
	Name    string   `yaml:"name"`
	Params  []string `yaml:"params"`
	Results []string `yaml:"results"`
}

// Meta хранит метаданные лабораторной работы из meta.yaml.
type Meta struct {
	ID                string              `yaml:"id"`
	Title             string              `yaml:"title"`
	ShortTitle        string              `yaml:"short_title"`
	Goal              string              `yaml:"goal"`
	Signatures        []string            `yaml:"signatures"`
	RequiredFunctions []FunctionSignature `yaml:"required_functions"`
	Constraints       []string            `yaml:"constraints"`
	PassCriteria      string              `yaml:"pass_criteria"`
}

// Lab объединяет метаданные, условие, теорию, шаблон и автотесты лабораторной.
type Lab struct {
	Meta     Meta
	Task     string
	Theory   string
	Template string
	TestFile string
}

var (
	all  map[string]*Lab
	once sync.Once
)

func load() {
	all = make(map[string]*Lab)
	for _, id := range []string{"gradient_descent"} {
		read := func(name string) string {
			b, err := labFiles.ReadFile("testdata/" + id + "/" + name)
			if err != nil {
				panic(fmt.Errorf("read lab file %s: %w", name, err))
			}
			return string(b)
		}
		var meta Meta
		if err := yaml.Unmarshal([]byte(read("meta.yaml")), &meta); err != nil {
			panic(fmt.Errorf("parse lab meta: %w", err))
		}
		all[meta.ID] = &Lab{
			Meta:     meta,
			Task:     read("task.md"),
			Theory:   read("theory.md"),
			Template: read("template.go"),
			TestFile: read("solution_test.go"),
		}
	}
}

// Get возвращает лабораторную работу по её идентификатору.
func Get(id string) (*Lab, error) {
	once.Do(load)
	lab, ok := all[id]
	if !ok {
		return nil, fmt.Errorf("unknown lab %q", id)
	}
	return lab, nil
}

// List возвращает все зарегистрированные лабораторные работы.
func List() []*Lab {
	once.Do(load)
	out := make([]*Lab, 0, len(all))
	for _, lab := range all {
		out = append(out, lab)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Meta.ID < out[j].Meta.ID
	})
	return out
}
