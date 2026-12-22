package main

import "testing"

func TestFirstUniqueChar(t *testing.T) {
	tests := []struct {
		name    string
		s       string
		wantR   rune
		wantOk  bool
	}{
		{"classic", "swiss", 'w', true},
		{"middle unique", "abcab", 'c', true},
		{"all repeated", "aabb", 0, false},
		{"single char", "x", 'x', true},
		{"empty", "", 0, false},
		{"cyrillic", "шалаш", 'л', true},
		{"unique at end", "aabbccd", 'd', true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotR, gotOk := FirstUniqueChar(tt.s)
			if gotR != tt.wantR || gotOk != tt.wantOk {
				t.Fatalf("FirstUniqueChar(%q) = %q, %v; ожидалось %q, %v", tt.s, gotR, gotOk, tt.wantR, tt.wantOk)
			}
		})
	}
}
