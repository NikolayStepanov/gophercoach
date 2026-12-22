package main

import (
	"bufio"
	"os"
)

func main() {
	in := bufio.NewReader(os.Stdin)
	out := bufio.NewWriter(os.Stdout)
	defer out.Flush()

	// TODO: прочитайте n, массив и target; выведите YES или NO.
	_, _ = in, out
}
