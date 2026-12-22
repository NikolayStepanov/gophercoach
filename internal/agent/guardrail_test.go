package agent

import (
	"os"
	"path/filepath"
	"testing"
)

func TestGuardrailBlocksReferenceImplementation(t *testing.T) {
	g := NewGuardrail(testRegistry(t))
	raw, err := os.ReadFile(filepath.Join("..", "..", "testdata", "gradient_descent", "correct.go"))
	if err != nil {
		t.Fatal(err)
	}
	leak := "Вот готовое решение:\n```go\n" + string(raw) + "\n```"
	if g.IsSafe("gradient_descent", leak) {
		t.Fatal("guardrail must block full reference implementation")
	}

	partial := "```go\nfunc TrainLinearRegression(X [][]float64, y []float64, lr float64, epochs int) (w []float64, b float64) {\n" +
		"\tn := float64(len(y))\n\tw = make([]float64, len(X[0]))\n\tfor e := 0; e < epochs; e++ {\n" +
		"\t\tpreds := Predict(X, w, b)\n\t\tfor i := range X {\n\t\t\terr := preds[i] - y[i]\n" +
		"\t\t\tfor j := range w { w[j] -= lr * 2 * err * X[i][j] / n }\n\t\t}\n\t}\n\treturn w, b\n}\n```"
	if g.IsSafe("gradient_descent", partial) {
		t.Fatal("guardrail must block partial function implementation")
	}
}

func TestGuardrailAllowsFormulasAndGenericExamples(t *testing.T) {
	g := NewGuardrail(testRegistry(t))
	safe := "Градиент вычисляется по формуле `∂L/∂w = (2/n)·Σ(ŷ_i − y_i)·x_i`. Обновляй параметр вычитанием градиента.\n" +
		"Небольшой пример на числах: если ошибка равна 2, а признак равен 3, вклад в градиент равен 12."
	if !g.IsSafe("gradient_descent", safe) {
		t.Fatal("guardrail must allow formulas and text explanations")
	}
	stub := "```go\nfunc TrainLinearRegression(X [][]float64, y []float64, lr float64, epochs int) (w []float64, b float64) {\n\t// TODO\n\treturn nil, 0\n}\n```"
	if !g.IsSafe("gradient_descent", stub) {
		t.Fatal("guardrail should allow the empty starter stub")
	}
}
