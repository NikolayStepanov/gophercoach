package main

func TrainLinearRegression(X [][]float64, y []float64, lr float64, epochs int) (w []float64, b float64) {
	for {
	}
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
