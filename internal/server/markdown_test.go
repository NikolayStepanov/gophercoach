package server

import (
	"path/filepath"
	"strings"
	"testing"

	"gophercoach/internal/tasks"
)

func TestRenderMarkdownMath(t *testing.T) {
	s := &Server{md: newMarkdownRenderer()}

	cases := []struct {
		name string
		src  string
		want []string
		not  []string
	}{
		{
			name: "inline and block math",
			src:  "Предсказание $\\hat{y}_i$:\n\n$$\n\\frac{1}{n} \\sum_{i=1}^{n} x_i\n$$\n",
			want: []string{`<span class="math-inline">\hat{y}_i</span>`, `<div class="math-display">\frac{1}{n} \sum_{i=1}^{n} x_i</div>`},
		},
		{
			name: "single line block math",
			src:  "$$ w_j := w_j - lr \\cdot g_j $$",
			want: []string{`<div class="math-display">w_j := w_j - lr \cdot g_j</div>`},
		},
		{
			name: "math inside code stays code",
			src:  "Код `$x$` и блок:\n\n```\n$y$\n$$\nz\n$$\n```\n",
			want: []string{"<code>$x$</code>", "$y$", "$$"},
			not:  []string{"math-inline", "math-display"},
		},
		{
			name: "currency is not math",
			src:  "Цена от $5 до $10, а это $ x$.",
			not:  []string{"math-inline", "math-display"},
		},
		{
			name: "html inside math is escaped",
			src:  "$<img src=x onerror=alert(1)>$",
			want: []string{"&lt;img"},
			not:  []string{"<img"},
		},
		{
			name: "raw html and javascript links are sanitized",
			src:  "<script>alert(1)</script>\n\n[click](javascript:alert(1))",
			not:  []string{"<script>", `href="javascript:`},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := string(s.renderMarkdown(tc.src))
			for _, w := range tc.want {
				if !strings.Contains(got, w) {
					t.Errorf("expected %q in output:\n%s", w, got)
				}
			}
			for _, n := range tc.not {
				if strings.Contains(got, n) {
					t.Errorf("did not expect %q in output:\n%s", n, got)
				}
			}
		})
	}
}

func TestLabTaskFormulasRenderAsMath(t *testing.T) {
	reg, err := tasks.New(tasks.Options{Dir: filepath.Join("..", "..", "testdata", "tasks")})
	if err != nil {
		t.Fatal(err)
	}
	lab, err := reg.Get("gradient_descent")
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{md: newMarkdownRenderer()}
	got := string(s.renderMarkdown(lab.Statement))
	if strings.Count(got, `class="math-display"`) < 5 {
		t.Fatalf("expected at least 5 display formulas in task.md, got:\n%s", got)
	}
	if !strings.Contains(got, `class="math-inline"`) {
		t.Fatalf("expected inline formulas in task.md, got:\n%s", got)
	}
}
