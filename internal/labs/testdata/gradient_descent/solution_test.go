package main

import (
	"math"
	"testing"
)

func makeDataset() (X [][]float64, y []float64) { //nolint:gocritic // X — обозначение матрицы признаков из условия задания.
	const n = 40
	X = make([][]float64, n)
	y = make([]float64, n)
	for i := range n {
		x1 := float64(i%10) * 0.3
		x2 := float64(i/10)*0.5 - 0.5
		X[i] = []float64{x1, x2}
		y[i] = 2.5*x1 - 1.5*x2 + 4.0
	}
	return X, y
}

func mse(x [][]float64, y, w []float64, b float64) float64 {
	preds := Predict(x, w, b)
	if len(preds) != len(y) {
		return math.Inf(1)
	}
	var sum float64
	for i := range y {
		diff := preds[i] - y[i]
		sum += diff * diff
	}
	return sum / float64(len(y))
}

func closeTo(got, want, tol float64) bool {
	return !math.IsNaN(got) && !math.IsInf(got, 0) && math.Abs(got-want) <= tol
}

func TestPredictSingleFeature(t *testing.T) {
	X := [][]float64{{1}, {2}, {3}}
	w := []float64{2.5}
	b := 1.0
	want := []float64{3.5, 6.0, 8.5}

	got := Predict(X, w, b)
	if len(got) != len(want) {
		t.Fatalf("Predict вернул %d предсказаний, ожидалось %d", len(got), len(want))
	}
	for i := range want {
		if !closeTo(got[i], want[i], 1e-9) {
			t.Errorf("Predict[%d] = %v, ожидалось %v", i, got[i], want[i])
		}
	}
}

func TestPredictMultipleFeatures(t *testing.T) {
	X := [][]float64{{1, 2}, {3, 4}, {0, 5}}
	w := []float64{2.0, -1.0}
	b := 0.5
	want := []float64{0.5, 2.5, -4.5}

	got := Predict(X, w, b)
	if len(got) != len(want) {
		t.Fatalf("Predict вернул %d предсказаний, ожидалось %d", len(got), len(want))
	}
	for i := range want {
		if !closeTo(got[i], want[i], 1e-9) {
			t.Errorf("Predict[%d] = %v, ожидалось %v", i, got[i], want[i])
		}
	}
}

func TestTrainConverges(t *testing.T) {
	X, y := makeDataset()
	w, b := TrainLinearRegression(X, y, 0.05, 4000)

	if len(w) != 2 {
		t.Fatalf("длина весов w = %d, ожидалось 2", len(w))
	}
	if !closeTo(w[0], 2.5, 0.02) {
		t.Errorf("w[0] = %v, ожидалось около 2.5 (проверьте направление обновления и усреднение градиента)", w[0])
	}
	if !closeTo(w[1], -1.5, 0.02) {
		t.Errorf("w[1] = %v, ожидалось около -1.5", w[1])
	}
	if !closeTo(b, 4.0, 0.02) {
		t.Errorf("b = %v, ожидалось около 4.0", b)
	}
}

func TestLossDecreases(t *testing.T) {
	X, y := makeDataset()
	prev := mse(X, y, nil, 0)

	for _, epochs := range []int{1, 2, 5, 10, 25, 50, 100} {
		w, b := TrainLinearRegression(X, y, 0.05, epochs)
		cur := mse(X, y, w, b)
		if math.IsNaN(cur) || math.IsInf(cur, 0) {
			t.Fatalf("MSE стала бесконечной или NaN после %d эпох — проверьте знак обновления и усреднение градиента", epochs)
		}
		if cur >= prev {
			t.Fatalf("MSE не уменьшилась после %d эпох: было %v, стало %v", epochs, prev, cur)
		}
		prev = cur
	}
}

func TestEdgeCases(t *testing.T) {
	X, y := makeDataset()

	w, b := TrainLinearRegression(nil, nil, 0.05, 100)
	if len(w) != 0 || b != 0 {
		t.Errorf("при пустых данных ожидались нулевые параметры, получено w=%v, b=%v", w, b)
	}

	for _, epochs := range []int{0, -3} {
		w, b = TrainLinearRegression(X, y, 0.05, epochs)
		if b != 0 {
			t.Errorf("при epochs=%d ожидалось b=0, получено %v", epochs, b)
		}
		for j, v := range w {
			if v != 0 {
				t.Errorf("при epochs=%d ожидалось w[%d]=0, получено %v", epochs, j, v)
			}
		}
	}

	w, b = TrainLinearRegression(X, y, 0, 100)
	if b != 0 {
		t.Errorf("при lr=0 ожидалось b=0, получено %v", b)
	}
	for j, v := range w {
		if v != 0 {
			t.Errorf("при lr=0 ожидалось w[%d]=0, получено %v", j, v)
		}
	}

	if got := Predict(nil, []float64{1, 2}, 3); len(got) != 0 {
		t.Errorf("Predict(nil, ...) должен возвращать пустой срез, получено %v", got)
	}
}
