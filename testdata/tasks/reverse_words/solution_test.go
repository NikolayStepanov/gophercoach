package main

import "testing"

func TestReverseWords(t *testing.T) {
	tests := []struct {
		name string
		s    string
		want string
	}{
		{"empty", "", ""},
		{"single", "hello", "hello"},
		{"three words", "hello world gopher", "gopher world hello"},
		{"repeated words", "go go go", "go go go"},
		{"two words", "мир труд", "труд мир"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ReverseWords(tt.s); got != tt.want {
				t.Fatalf("ReverseWords(%q) = %q, ожидалось %q", tt.s, got, tt.want)
			}
		})
	}
}
