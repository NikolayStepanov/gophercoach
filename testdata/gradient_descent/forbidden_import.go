package main

import "os/exec"

func TrainLinearRegression(X [][]float64, y []float64, lr float64, epochs int) (w []float64, b float64) {
	_ = exec.Command("echo", "hello")
	return nil, 0
}

func Predict(X [][]float64, w []float64, b float64) []float64 {
	return make([]float64, len(X))
}

func main() {}
