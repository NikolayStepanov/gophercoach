package main

import "testing"

func TestWordFrequency(t *testing.T) {
	tests := []struct {
		name string
		s    string
		want map[string]int
	}{
		{"empty", "", map[string]int{}},
		{"single", "gopher", map[string]int{"gopher": 1}},
		{"basic", "go is go", map[string]int{"go": 2, "is": 1}},
		{"case insensitive", "Go GO go", map[string]int{"go": 3}},
		{"cyrillic", "мир труд мир", map[string]int{"мир": 2, "труд": 1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := WordFrequency(tt.s)
			if got == nil {
				t.Fatalf("WordFrequency(%q) вернула nil, ожидалась карта %v", tt.s, tt.want)
			}
			if len(got) != len(tt.want) {
				t.Fatalf("WordFrequency(%q) = %v, ожидалось %v", tt.s, got, tt.want)
			}
			for word, count := range tt.want {
				if got[word] != count {
					t.Fatalf("WordFrequency(%q)[%q] = %d, ожидалось %d (карта %v)", tt.s, word, got[word], count, got)
				}
			}
		})
	}
}
