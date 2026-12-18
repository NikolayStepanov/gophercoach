package privacy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSanitizeText(t *testing.T) {
	input := "Студент: Иванов Иван Иванович, код SL-7K9P2M, email ivan.ivanov@example.com, тел. +7 (912) 345-67-89, @ivan_ivanov, путь C:\\Users\\IvanIvanov\\lab.go"
	got := Sanitize(input)
	for _, forbidden := range []string{"Иванов", "SL-7K9P2M", "ivan.ivanov@example.com", "912", "@ivan_ivanov", "IvanIvanov"} {
		if strings.Contains(got, forbidden) {
			t.Errorf("Sanitize left %q in %q", forbidden, got)
		}
	}
}

func TestSanitizeCode(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "testdata", "gradient_descent", "pii_leak.go"))
	if err != nil {
		t.Fatal(err)
	}
	got := SanitizeCode(string(raw))
	for _, forbidden := range []string{"Иванов", "ИВТ-301", "example.com", "912", "SL-7K9P2M", "ivan_ivanov", "IvanIvanov"} {
		if strings.Contains(got, forbidden) {
			t.Errorf("SanitizeCode left %q in:\n%s", forbidden, got)
		}
	}
	if !strings.Contains(got, "func TrainLinearRegression") || !strings.Contains(got, "gradW[j] +=") {
		t.Errorf("SanitizeCode damaged Go code:\n%s", got)
	}
	if strings.Contains(got, "//") {
		t.Errorf("SanitizeCode left comments:\n%s", got)
	}
}
