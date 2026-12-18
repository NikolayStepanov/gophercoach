package main

// TrainLinearRegression обучает линейную регрессию методом градиентного спуска.
//
//nolint:revive,gocritic // Параметры шаблона не используются до реализации; X — обозначение матрицы признаков из условия.
func TrainLinearRegression(X [][]float64, y []float64, lr float64, epochs int) (w []float64, b float64) {
	// TODO: инициализируйте веса нулями и выполните epochs итераций обновления.
	return nil, 0
}

// Predict возвращает предсказания модели для матрицы признаков X.
//
//nolint:revive,gocritic // Параметры шаблона не используются до реализации; X — обозначение матрицы признаков из условия.
func Predict(X [][]float64, w []float64, b float64) []float64 {
	// TODO: вычислите y_hat[i] = sum(X[i][j] * w[j]) + b для каждого примера.
	return nil
}

func main() {
	// Здесь можно вызвать свои функции на тестовых данных для самопроверки.
}
