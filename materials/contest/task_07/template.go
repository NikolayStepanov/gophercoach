package main

import (
	"bufio"
	"os"
)

func main() {
	in := bufio.NewReader(os.Stdin)
	out := bufio.NewWriter(os.Stdout)
	defer out.Flush()

	// TODO: прочитайте входные данные из in и выведите ответ в out.
	// Формат входных и выходных данных описан в task.md.
	_, _ = in, out
}
