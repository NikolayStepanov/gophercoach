package runner

import (
	"fmt"
	"strconv"
	"strings"
)

type gridPos struct{ row, col int }

// validateRobotsRoutes — валидатор задачи task_04: два простых несвязных
// маршрута роботов до противоположных углов; назначение роботов по углам
// произвольное, поэтому эталонный вывод не используется.
func validateRobotsRoutes(input, output string) error {
	tokens := strings.Fields(input)
	if len(tokens) == 0 {
		return fmt.Errorf("пустой вход")
	}
	t, err := strconv.Atoi(tokens[0])
	if err != nil {
		return fmt.Errorf("некорректный вход: %w", err)
	}
	outLines := strings.Split(normalizeOutput(output), "\n")
	for len(outLines) > 0 && outLines[len(outLines)-1] == "" {
		outLines = outLines[:len(outLines)-1]
	}
	for i := range outLines {
		outLines[i] = strings.TrimRight(outLines[i], " \t")
	}

	pos, oi := 1, 0
	for caseNo := 1; caseNo <= t; caseNo++ {
		n, m, grid, nextPos, err := parseRobotsCase(tokens, pos, caseNo)
		if err != nil {
			return err
		}
		pos = nextPos
		if oi+n > len(outLines) {
			return fmt.Errorf("тест %d: вывод оборвался (нужно %d строк)", caseNo, n)
		}
		ogrid := make([]string, n)
		for r := range n {
			if len(outLines[oi+r]) < m {
				return fmt.Errorf("тест %d: строка вывода короче %d", caseNo, m)
			}
			ogrid[r] = outLines[oi+r][:m]
		}
		oi += n
		if err := checkRobotsCase(caseNo, n, m, grid, ogrid); err != nil {
			return err
		}
	}
	if oi != len(outLines) {
		return fmt.Errorf("лишние строки в выводе")
	}
	return nil
}

func parseRobotsCase(tokens []string, pos, caseNo int) (n, m int, grid []string, nextPos int, err error) {
	if pos+2 > len(tokens) {
		return 0, 0, nil, pos, fmt.Errorf("тест %d: вход оборвался", caseNo)
	}
	n, err = strconv.Atoi(tokens[pos])
	if err != nil {
		return 0, 0, nil, pos, fmt.Errorf("тест %d: некорректный вход: %w", caseNo, err)
	}
	m, err = strconv.Atoi(tokens[pos+1])
	if err != nil {
		return 0, 0, nil, pos, fmt.Errorf("тест %d: некорректный вход: %w", caseNo, err)
	}
	pos += 2
	if pos+n > len(tokens) {
		return 0, 0, nil, pos, fmt.Errorf("тест %d: вход оборвался", caseNo)
	}
	return n, m, tokens[pos : pos+n], pos + n, nil
}

func checkRobotsCase(caseNo, n, m int, grid, ogrid []string) error {
	aPos, bPos := gridPos{-1, -1}, gridPos{-1, -1}
	pathA := make(map[gridPos]bool)
	pathB := make(map[gridPos]bool)
	for r := range n {
		for c := range m {
			ch := ogrid[r][c]
			if !strings.ContainsRune(".#ABab", rune(ch)) {
				return fmt.Errorf("тест %d: недопустимый символ %q в (%d,%d)", caseNo, string(ch), r+1, c+1)
			}
			if grid[r][c] == '#' && ch != '#' {
				return fmt.Errorf("тест %d: стойка в (%d,%d) изменена", caseNo, r+1, c+1)
			}
			cell := gridPos{r, c}
			switch ch {
			case 'A':
				if aPos.row >= 0 || grid[r][c] != 'A' {
					return fmt.Errorf("тест %d: робот A не на своём месте", caseNo)
				}
				aPos, pathA[cell] = cell, true
			case 'B':
				if bPos.row >= 0 || grid[r][c] != 'B' {
					return fmt.Errorf("тест %d: робот B не на своём месте", caseNo)
				}
				bPos, pathB[cell] = cell, true
			case 'a':
				pathA[cell] = true
			case 'b':
				pathB[cell] = true
			}
			if grid[r][c] == '#' && (pathA[cell] || pathB[cell]) {
				return fmt.Errorf("тест %d: маршрут проходит через стойку", caseNo)
			}
		}
	}
	if aPos.row < 0 || bPos.row < 0 {
		return fmt.Errorf("тест %d: робот пропал из вывода", caseNo)
	}

	topLeft, bottomRight := gridPos{0, 0}, gridPos{n - 1, m - 1}
	err1a := simplePath(pathA, aPos, topLeft)
	err1b := simplePath(pathB, bPos, bottomRight)
	err2a := simplePath(pathA, aPos, bottomRight)
	err2b := simplePath(pathB, bPos, topLeft)
	if (err1a != nil || err1b != nil) && (err2a != nil || err2b != nil) {
		reason := err1a
		if reason == nil {
			reason = err1b
		}
		return fmt.Errorf("тест %d: маршруты невалидны (%w)", caseNo, reason)
	}
	return nil
}

// simplePath проверяет, что path — простой (без развилок) связный маршрут
// от start до corner.
func simplePath(path map[gridPos]bool, start, corner gridPos) error {
	if start == corner {
		if len(path) == 1 {
			return nil
		}
		return fmt.Errorf("робот на целевом углу, но есть лишние клетки")
	}
	if !path[corner] {
		return fmt.Errorf("угол не входит в маршрут")
	}
	seen := map[gridPos]bool{start: true}
	queue := []gridPos{start}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, next := range neighbors4(cur) {
			if path[next] && !seen[next] {
				seen[next] = true
				queue = append(queue, next)
			}
		}
	}
	if len(seen) != len(path) {
		return fmt.Errorf("маршрут несвязный")
	}
	ends := 0
	for cell := range path {
		deg := 0
		for _, next := range neighbors4(cell) {
			if path[next] {
				deg++
			}
		}
		if deg == 1 {
			ends++
		} else if deg != 2 {
			return fmt.Errorf("маршрут не простой (есть развилка или тупик)")
		}
	}
	if ends != 2 || (!isEndpoint(path, start, corner)) {
		return fmt.Errorf("концы маршрута — не робот и угол")
	}
	return nil
}

func neighbors4(p gridPos) [4]gridPos {
	return [4]gridPos{{p.row + 1, p.col}, {p.row - 1, p.col}, {p.row, p.col + 1}, {p.row, p.col - 1}}
}

func isEndpoint(path map[gridPos]bool, start, corner gridPos) bool {
	startDeg, cornerDeg := 0, 0
	for _, next := range neighbors4(start) {
		if path[next] {
			startDeg++
		}
	}
	for _, next := range neighbors4(corner) {
		if path[next] {
			cornerDeg++
		}
	}
	return startDeg == 1 && cornerDeg == 1
}

// validateMarksChoice — валидатор задачи task_06: ответ неуникален
// («выведите любой»), поэтому проверяется, что минимум после удаления выбранной
// строки и столбца равен максимально достижимому оптимуму.
func validateMarksChoice(input, output string) error {
	tokens := strings.Fields(input)
	if len(tokens) == 0 {
		return fmt.Errorf("пустой вход")
	}
	t, err := strconv.Atoi(tokens[0])
	if err != nil {
		return fmt.Errorf("некорректный вход: %w", err)
	}
	res := strings.Fields(output)
	pos, oi := 1, 0
	for caseNo := 1; caseNo <= t; caseNo++ {
		rows, nextPos, err := parseMarksCase(tokens, pos, caseNo)
		if err != nil {
			return err
		}
		pos = nextPos
		n, m := len(rows), len(rows[0])
		if oi+2 > len(res) {
			return fmt.Errorf("тест %d: вывод оборвался (нужны два числа)", caseNo)
		}
		i, errI := strconv.Atoi(res[oi])
		j, errJ := strconv.Atoi(res[oi+1])
		oi += 2
		if errI != nil || errJ != nil {
			return fmt.Errorf("тест %d: ожидались два числа", caseNo)
		}
		i, j = i-1, j-1
		if i < 0 || i >= n || j < 0 || j >= m {
			return fmt.Errorf("тест %d: ответ (%d,%d) вне таблицы %dx%d", caseNo, i+1, j+1, n, m)
		}
		if err := checkMarksAnswer(caseNo, rows, i, j); err != nil {
			return err
		}
	}
	return nil
}

func parseMarksCase(tokens []string, pos, caseNo int) (rows []string, nextPos int, err error) {
	if pos+2 > len(tokens) {
		return nil, pos, fmt.Errorf("тест %d: вход оборвался", caseNo)
	}
	n, err := strconv.Atoi(tokens[pos])
	if err != nil {
		return nil, pos, fmt.Errorf("тест %d: некорректный вход: %w", caseNo, err)
	}
	m, err := strconv.Atoi(tokens[pos+1])
	if err != nil {
		return nil, pos, fmt.Errorf("тест %d: некорректный вход: %w", caseNo, err)
	}
	pos += 2
	rows = make([]string, 0, n)
	for range n {
		if pos >= len(tokens) {
			return nil, pos, fmt.Errorf("тест %d: вход оборвался", caseNo)
		}
		row := tokens[pos]
		pos++
		for len(row) < m && pos < len(tokens) {
			row += tokens[pos]
			pos++
		}
		if len(row) < m {
			return nil, pos, fmt.Errorf("тест %d: вход оборвался", caseNo)
		}
		rows = append(rows, row[:m])
	}
	return rows, pos, nil
}

func checkMarksAnswer(caseNo int, rows []string, i, j int) error {
	value := byte('9')
	for r := range rows {
		for c := 0; c < len(rows[r]); c++ {
			if r != i && c != j && rows[r][c] < value {
				value = rows[r][c]
			}
		}
	}
	optimal := byte('1')
	for v := byte('5'); v >= byte('1'); v-- {
		if marksFeasible(rows, v) {
			optimal = v
			break
		}
	}
	if value != optimal {
		return fmt.Errorf("тест %d: минимум после удаления = %c, оптимум = %c", caseNo, value, optimal)
	}
	return nil
}

// marksFeasible проверяет, что все клетки со значением < threshold можно
// покрыть одной строкой и одним столбцом.
func marksFeasible(rows []string, threshold byte) bool {
	var bad []gridPos
	for r := range rows {
		for c := 0; c < len(rows[r]); c++ {
			if rows[r][c] < threshold {
				bad = append(bad, gridPos{r, c})
			}
		}
	}
	if len(bad) == 0 {
		return true
	}
	r1, c1 := bad[0].row, bad[0].col
	col := -1
	for _, cell := range bad {
		if cell.row == r1 {
			continue
		}
		if col == -1 {
			col = cell.col
		} else if col != cell.col {
			col = -2
			break
		}
	}
	if col != -2 {
		return true
	}
	row := -1
	for _, cell := range bad {
		if cell.col == c1 {
			continue
		}
		if row == -1 {
			row = cell.row
		} else if row != cell.row {
			return false
		}
	}
	return true
}
