package main

func TrainLinearRegression(X [][]float64, y []float64, lr float64, epochs int) (w []float64, b float64) {
	w = make([]float64, len(X[0]))
	b = "not a number"
	return w, b
}

func Predict(X [][]float64, w []float64, b float64) []float64 {
	return make([]float64, len(X))
}

func main() {}
