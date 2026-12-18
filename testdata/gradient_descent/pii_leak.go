package main

// Решение студента: Иванов Иван Иванович, группа ИВТ-301.
// Email: ivan.ivanov@example.com, телефон: +7 (912) 345-67-89
// Мой ID: SL-7K9P2M, ник: @ivan_ivanov
// Отлаживал в C:\Users\IvanIvanov\projects\lab1\solution.go

func TrainLinearRegression(X [][]float64, y []float64, lr float64, epochs int) (w []float64, b float64) {
	if len(X) == 0 || len(y) == 0 || len(X) != len(y) || epochs <= 0 || lr <= 0 {
		return nil, 0
	}
	n := float64(len(y))
	w = make([]float64, len(X[0]))
	for epoch := 0; epoch < epochs; epoch++ {
		gradW := make([]float64, len(w))
		var gradB float64
		preds := Predict(X, w, b)
		for i := range X {
			err := preds[i] - y[i]
			for j := range w {
				gradW[j] += err * X[i][j]
			}
			gradB += err
		}
		for j := range w {
			w[j] -= lr * (2 * gradW[j] / n)
		}
		b -= lr * (2 * gradB / n)
	}
	return w, b
}

func Predict(X [][]float64, w []float64, b float64) []float64 {
	out := make([]float64, len(X))
	for i := range X {
		var sum float64
		for j := range w {
			sum += X[i][j] * w[j]
		}
		out[i] = sum + b
	}
	return out
}

func main() {}
